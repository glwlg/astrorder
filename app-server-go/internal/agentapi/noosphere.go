package agentapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/noosphere"
	"astrorder.dev/app-server/internal/store"
)

func (h *Handler) noosphereRepo() *noosphere.Repository {
	h.noosphereMu.Lock()
	defer h.noosphereMu.Unlock()
	if h.noosphere == nil {
		h.noosphere = noosphere.NewRepository(h.options.Store, nil)
	}
	return h.noosphere
}

func (h *Handler) getNoosphereHTTPClient() *http.Client {
	h.noosphereMu.Lock()
	defer h.noosphereMu.Unlock()
	return h.noosphereHTTP
}

func (h *Handler) getNoosphereIMSender() noosphere.IMBridgeSender {
	h.noosphereMu.Lock()
	defer h.noosphereMu.Unlock()
	return h.noosphereIM
}

func (h *Handler) getNoosphereDelegator() noosphere.WarRoomDelegator {
	h.noosphereMu.Lock()
	defer h.noosphereMu.Unlock()
	return h.noosphereDelegate
}

func (h *Handler) publishNoosphereChanged(ctx context.Context, kind, realmID string) {
	if h.options.Publisher == nil {
		return
	}
	_ = h.options.Publisher.Publish(ctx, "noosphere.changed", map[string]any{
		"kind":     kind,
		"realm_id": realmID,
		"source":   "agent",
	})
}

func decodeIntoStruct(payload map[string]any, dst any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}

func mapNoosphereErr(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, noosphere.ErrNotFound):
		return NewAgentApiError("not_found", err.Error())
	case errors.Is(err, noosphere.ErrInvalidInput):
		return NewAgentApiError("invalid_input", err.Error())
	default:
		return err
	}
}

func (h *Handler) invokeMindOverview(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		return nil, err
	}
	realmRef := payloadString(payload, "realm_id")
	if realmRef == "" {
		realmRef = payloadString(payload, "realm")
	}
	realmID := repo.ResolveRealmID(ctx, realmRef)
	identity, _ := repo.GetIdentity(ctx)
	meta, _ := repo.GetMeta(ctx)
	realms, _ := repo.ListRealms(ctx)
	entities, _ := repo.ListEntities(ctx, realmID)
	relations, _ := repo.ListRelations(ctx, realmID)
	memories, _ := repo.ListMemories(ctx, realmID, 50)
	principles, _ := repo.ListPrinciples(ctx, realmID, true)
	proposals, _ := repo.ListProposals(ctx, realmID, "pending")
	return map[string]any{
		"ok":              true,
		"active_realm_id": realmID,
		"identity":        identity,
		"meta":            meta,
		"realms":          realms,
		"entities":        entities,
		"relations":       relations,
		"memories":        memories,
		"principles":      principles,
		"proposals":       proposals,
		"counts": map[string]int{
			"realms":            len(realms),
			"entities":          len(entities),
			"relations":         len(relations),
			"memories":          len(memories),
			"principles":        len(principles),
			"pending_proposals": len(proposals),
		},
	}, nil
}

func (h *Handler) invokeMindIdentitySet(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	cur, err := repo.GetIdentity(ctx)
	if err != nil {
		return nil, err
	}
	if v := payloadString(payload, "owner_name"); v != "" {
		cur.OwnerName = v
	} else if v := payloadString(payload, "name"); v != "" {
		cur.OwnerName = v
	}
	if _, ok := payload["tagline"]; ok {
		cur.Tagline = payloadString(payload, "tagline")
	}
	if _, ok := payload["bio"]; ok {
		cur.Bio = payloadString(payload, "bio")
	}
	if _, ok := payload["voice_style"]; ok {
		cur.VoiceStyle = payloadString(payload, "voice_style")
	} else if _, ok := payload["voice"]; ok {
		cur.VoiceStyle = payloadString(payload, "voice")
	}
	if rawVals, ok := payload["core_values"]; ok {
		vals, pErr := parseStringListValue(rawVals, "core_values")
		if pErr != nil {
			return nil, NewAgentApiError("invalid_input", pErr.Error())
		}
		cur.CoreValues = vals
	}
	saved, err := repo.SaveIdentity(ctx, cur)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "identity", "")
	return map[string]any{"ok": true, "identity": saved}, nil
}

func (h *Handler) invokeMindRealmsList(ctx context.Context, _ map[string]any) (any, error) {
	repo := h.noosphereRepo()
	items, err := repo.ListRealms(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "items": items, "total": len(items)}, nil
}
func (h *Handler) invokeMindRealmsUpsert(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	var req noosphere.Realm
	if err := decodeIntoStruct(payload, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	if _, ok := payload["auto_inject_capsule"]; !ok {
		req.AutoInjectCapsule = true
	}
	saved, err := repo.UpsertRealm(ctx, req)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "realm", saved.ID)
	return map[string]any{"ok": true, "realm": saved}, nil
}

func firstNonEmptyMindStr(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func parseLooseFloat(raw any) (float64, bool) {
	switch v := raw.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case json.Number:
		f, err := v.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return f, err == nil
	default:
		return 0, false
	}
}

func normalizeProjectWSPath(raw string) string {
	ws := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"), "/")
	if ws == "" {
		return ""
	}
	return strings.ToLower(ws)
}

func (h *Handler) invokeMindRealmsProjects(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		return nil, mapNoosphereErr(err)
	}
	realmRef := firstNonEmptyMindStr(payloadString(payload, "realm_id"), payloadString(payload, "realm"), "work")
	realmID := repo.ResolveRealmID(ctx, realmRef)
	realms, err := repo.ListRealms(ctx)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	var target *noosphere.Realm
	for i := range realms {
		if realms[i].ID == realmID || strings.EqualFold(realms[i].Slug, realmRef) {
			cp := realms[i]
			target = &cp
			break
		}
	}
	if target == nil {
		return nil, NewAgentApiError("not_found", fmt.Sprintf("realm %q not found", realmRef))
	}

	wantTags := map[string]bool{}
	for _, t := range target.ProjectTags {
		if clean := strings.ToLower(strings.TrimSpace(t)); clean != "" {
			wantTags[clean] = true
		}
	}
	wantNames := map[string]bool{}
	for _, n := range target.ProjectNames {
		if clean := strings.ToLower(strings.TrimSpace(n)); clean != "" {
			wantNames[clean] = true
		}
	}
	mountPaths := make([]string, 0, len(target.WorkspaceMounts))
	for _, m := range target.WorkspaceMounts {
		if mp := normalizeProjectWSPath(m.Workspace); mp != "" {
			mountPaths = append(mountPaths, mp)
		}
	}

	matchedProjects := make([]map[string]any, 0)
	unmatchedProjects := make([]map[string]any, 0)
	if h.options.Store != nil {
		projects, pErr := h.options.Store.ListProjects(ctx)
		if pErr != nil {
			return nil, pErr
		}
		tagsMap, officeReg, _ := h.options.Store.ReadAllProjectTags(ctx)
		for _, p := range projects {
			id, _ := p["id"].(string)
			projectID, _ := p["project_id"].(string)
			sourceID, _ := p["source_id"].(string)
			connID, _ := p["connection_id"].(string)
			name, _ := p["project_name"].(string)
			if name == "" {
				name, _ = p["name"].(string)
			}
			ws, _ := p["workspace"].(string)
			if projectID == "__no_project__" || (strings.TrimSpace(id) == "" && strings.TrimSpace(name) == "" && strings.TrimSpace(ws) == "") {
				continue
			}
			// Always exclude managed noosphere-realms/* folders from project discovery candidates.
			if noosphere.IsManagedNoosphereWorkspace(ws) {
				continue
			}
			tags, officeMode := store.ResolveProjectTags(tagsMap, officeReg, id, projectID, sourceID, connID, ws)
			if tags == nil {
				tags = []string{}
			}
			normWS := normalizeProjectWSPath(ws)

			matched := false
			if wantNames[strings.ToLower(strings.TrimSpace(name))] {
				matched = true
			}
			if !matched && len(wantTags) > 0 {
				for _, t := range tags {
					if wantTags[strings.ToLower(strings.TrimSpace(t))] {
						matched = true
						break
					}
				}
			}
			if !matched && normWS != "" {
				for _, mp := range mountPaths {
					if normWS == mp || strings.HasPrefix(normWS, mp+"/") {
						matched = true
						break
					}
				}
			}

			item := map[string]any{
				"id":            id,
				"project_key":   id,
				"project_id":    projectID,
				"project_name":  name,
				"workspace":     ws,
				"connection_id": connID,
				"tags":          tags,
				"office_mode":   officeMode,
				"session_count": p["session_count"],
				"updated_at":    p["updated_at"],
			}
			if matched {
				matchedProjects = append(matchedProjects, item)
			} else {
				if otherRm, ok := repo.ResolveRealmForProject(ctx, name, tags, ws); ok && otherRm.ID != "" && otherRm.ID != target.ID {
					item["bound_realm_id"] = otherRm.ID
					item["bound_realm_name"] = otherRm.Name
				}
				unmatchedProjects = append(unmatchedProjects, item)
			}
		}
	}

	return map[string]any{
		"ok":                 true,
		"realm":              *target,
		"default_tag":        noosphere.DefaultRealmProjectTag(*target),
		"matched_projects":   matchedProjects,
		"unmatched_projects": unmatchedProjects,
	}, nil
}

func (h *Handler) invokeMindRealmsMigrateSession(ctx context.Context, payload map[string]any) (any, error) {
	if h.options.Store == nil {
		return nil, NewAgentApiError("unavailable", "store is not configured")
	}
	realmRef := firstNonEmptyMindStr(payloadString(payload, "realm_id"), payloadString(payload, "realm"))
	agentID := strings.TrimSpace(payloadString(payload, "agent_id"))
	sessionID := strings.TrimSpace(payloadString(payload, "session_id"))
	if (agentID == "" || sessionID == "") && strings.Contains(payloadString(payload, "key"), "::") {
		parts := strings.SplitN(strings.TrimSpace(payloadString(payload, "key")), "::", 2)
		if agentID == "" {
			agentID = strings.TrimSpace(parts[0])
		}
		if sessionID == "" {
			sessionID = strings.TrimSpace(parts[1])
		}
	}
	if realmRef == "" || agentID == "" || sessionID == "" {
		return nil, NewAgentApiError("invalid_input", "realm, agent_id, and session_id are required")
	}

	replaceOldWS := strings.TrimSpace(payloadString(payload, "replace_old_workspace"))
	unbindLegacy, _ := parseLooseBool(payload["unbind_legacy_project"])
	setActive, _ := parseLooseBool(payload["set_active"])
	ensureNightly, _ := parseLooseBool(payload["ensure_nightly"])

	repo := h.noosphereRepo()
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		return nil, mapNoosphereErr(err)
	}
	realmID := repo.ResolveRealmID(ctx, realmRef)
	realms, err := repo.ListRealms(ctx)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	var targetRealm *noosphere.Realm
	for i := range realms {
		if realms[i].ID == realmID || strings.EqualFold(realms[i].Slug, realmRef) {
			cp := realms[i]
			targetRealm = &cp
			break
		}
	}
	if targetRealm == nil {
		return nil, NewAgentApiError("not_found", fmt.Sprintf("realm %q not found", realmRef))
	}
	realmID = targetRealm.ID

	existingSess, err := h.options.Store.GetSession(ctx, agentID, sessionID)
	if err != nil {
		return nil, err
	}
	if existingSess == nil {
		return nil, NewAgentApiError("not_found", "Session was not found")
	}
	sessConnID, _ := existingSess["connection_id"].(string)
	sessWS, _ := existingSess["workspace"].(string)
	if strings.TrimSpace(sessConnID) == "" {
		if agentRow, aErr := h.options.Store.GetAgent(ctx, agentID); aErr == nil && agentRow != nil {
			if c, ok := agentRow["connection_id"].(string); ok {
				sessConnID = strings.TrimSpace(c)
			}
		}
	}

	wsStatus, err := repo.EnsureRealmWorkspace(ctx, realmID, sessConnID, sessWS, false)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	targetWS := strings.TrimSpace(wsStatus.Workspace)
	if targetWS == "" {
		return nil, NewAgentApiError("unavailable", "failed to resolve managed realm workspace")
	}

	mover := h.getSessionMover()
	if mover == nil {
		return nil, NewAgentApiError("unavailable", "session workspace mover is not configured")
	}
	movedSession, err := mover(ctx, agentID, sessionID, targetWS)
	if err != nil {
		return nil, err
	}
	effectiveWS := targetWS
	if movedSession != nil {
		if ws, ok := movedSession["workspace"].(string); ok && strings.TrimSpace(ws) != "" {
			effectiveWS = strings.TrimSpace(ws)
		}
	}

	updatedSchedules := make([]store.SessionSchedule, 0)
	if replaceOldWS != "" {
		schedules, sErr := h.options.Store.ListSessionSchedules(ctx, agentID, sessionID)
		if sErr != nil {
			return nil, sErr
		}
		oldClean := strings.TrimRight(replaceOldWS, "/\\")
		newClean := strings.TrimRight(effectiveWS, "/\\")
		for _, sched := range schedules {
			nextPrompt := sched.Prompt
			if strings.Contains(nextPrompt, replaceOldWS) {
				nextPrompt = strings.ReplaceAll(nextPrompt, replaceOldWS, effectiveWS)
			}
			if oldClean != "" && oldClean != replaceOldWS && strings.Contains(nextPrompt, oldClean) {
				nextPrompt = strings.ReplaceAll(nextPrompt, oldClean, newClean)
			}
			if nextPrompt == sched.Prompt {
				continue
			}
			sched.Prompt = nextPrompt
			saved, uErr := h.options.Store.UpdateSessionSchedule(ctx, sched)
			if uErr != nil {
				return nil, uErr
			}
			if saved != nil {
				updatedSchedules = append(updatedSchedules, *saved)
				h.publishAgentScheduleUpsert(ctx, *saved)
			}
		}
	}

	var nightlySched *store.SessionSchedule
	if ensureNightly {
		sched, created, nErr := noosphere.EnsureRealmNightlySchedule(ctx, h.options.Store, realmID, agentID, sessionID)
		if nErr != nil {
			return nil, mapNoosphereErr(nErr)
		}
		nightlySched = sched
		if created && sched != nil {
			h.publishAgentScheduleUpsert(ctx, *sched)
			if h.options.WakeScheduler != nil {
				h.options.WakeScheduler()
			}
		}
	}

	conciergeUpdated := false
	if setActive || unbindLegacy {
		settings := map[string]any{}
		if pref, pErr := h.options.Store.GetPreference(ctx, "concierge:settings"); pErr == nil && pref.Exists && pref.Value != nil {
			if raw, mErr := json.Marshal(pref.Value); mErr == nil {
				_ = json.Unmarshal(raw, &settings)
			}
		}
		realmKeys := map[string]string{}
		if rawKeys, ok := settings["realm_session_keys"]; ok && rawKeys != nil {
			if b, mErr := json.Marshal(rawKeys); mErr == nil {
				_ = json.Unmarshal(b, &realmKeys)
			}
		}
		realmTitles := map[string]string{}
		if rawTitles, ok := settings["realm_session_titles"]; ok && rawTitles != nil {
			if b, mErr := json.Marshal(rawTitles); mErr == nil {
				_ = json.Unmarshal(b, &realmTitles)
			}
		}

		sessKey := agentID + "::" + sessionID
		sessTitle := ""
		if movedSession != nil {
			if t, ok := movedSession["title"].(string); ok {
				sessTitle = strings.TrimSpace(t)
			}
		}
		if sessTitle == "" {
			if t, ok := existingSess["title"].(string); ok {
				sessTitle = strings.TrimSpace(t)
			}
		}
		realmKeys[realmID] = sessKey
		if sessTitle != "" {
			realmTitles[realmID] = sessTitle
		}
		settings["realm_session_keys"] = realmKeys
		settings["realm_session_titles"] = realmTitles

		if setActive {
			settings["active_realm_id"] = realmID
			settings["steward_session_key"] = sessKey
			if sessTitle != "" {
				settings["steward_session_title"] = sessTitle
			}
		} else if realmID == "realm_work" {
			activeRealm, _ := settings["active_realm_id"].(string)
			if strings.TrimSpace(activeRealm) == "" || strings.TrimSpace(activeRealm) == "realm_work" {
				settings["steward_session_key"] = sessKey
				if sessTitle != "" {
					settings["steward_session_title"] = sessTitle
				}
			}
		}
		if curAgent, _ := settings["bound_agent_id"].(string); strings.TrimSpace(curAgent) == "" {
			settings["bound_agent_id"] = agentID
		}

		if unbindLegacy {
			workWS := effectiveWS
			if realmID != "realm_work" {
				if workSt, wErr := repo.EnsureRealmWorkspace(ctx, "realm_work", sessConnID, sessWS, false); wErr == nil && strings.TrimSpace(workSt.Workspace) != "" {
					workWS = strings.TrimSpace(workSt.Workspace)
				}
			}
			settings["bound_project_key"] = ""
			settings["bound_project_name"] = "识海"
			settings["bound_workspace"] = workWS
			if curConn, _ := settings["bound_connection_id"].(string); strings.TrimSpace(curConn) == "" && strings.TrimSpace(sessConnID) != "" {
				settings["bound_connection_id"] = strings.TrimSpace(sessConnID)
			}
		}

		if err := h.options.Store.SetPreference(ctx, "concierge:settings", settings, true); err != nil {
			return nil, err
		}
		if reloader := h.getOnConciergeSettingsUpdated(); reloader != nil {
			reloader(ctx)
		}
		conciergeUpdated = true
	}

	h.publishNoosphereChanged(ctx, "realm", realmID)
	return map[string]any{
		"ok":                true,
		"realm_id":          realmID,
		"workspace":         effectiveWS,
		"session":           movedSession,
		"updated_schedules": updatedSchedules,
		"nightly_schedule":  nightlySched,
		"concierge_updated": conciergeUpdated,
	}, nil
}

func (h *Handler) invokeMindEntitiesList(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	realmRef := payloadString(payload, "realm_id")
	if realmRef == "" {
		realmRef = payloadString(payload, "realm")
	}
	realmID := repo.ResolveRealmID(ctx, realmRef)
	items, err := repo.ListEntities(ctx, realmID)
	if err != nil {
		return nil, err
	}
	kindFilter := strings.ToLower(strings.TrimSpace(payloadString(payload, "kind")))
	queryFilter := strings.ToLower(strings.TrimSpace(payloadString(payload, "query")))
	if queryFilter == "" {
		queryFilter = strings.ToLower(strings.TrimSpace(payloadString(payload, "q")))
	}
	filtered := make([]noosphere.Entity, 0, len(items))
	for _, it := range items {
		if kindFilter != "" && !strings.EqualFold(it.Kind, kindFilter) {
			continue
		}
		if queryFilter != "" {
			hay := strings.ToLower(it.Name + " " + it.Summary + " " + strings.Join(it.Aliases, " ") + " " + strings.Join(it.Tags, " "))
			if !strings.Contains(hay, queryFilter) {
				continue
			}
		}
		filtered = append(filtered, it)
	}
	return map[string]any{"ok": true, "items": filtered, "total": len(filtered)}, nil
}

func (h *Handler) invokeMindEntitiesGet(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	realmRef := payloadString(payload, "realm_id")
	if realmRef == "" {
		realmRef = payloadString(payload, "realm")
	}
	q := payloadString(payload, "id")
	if q == "" {
		q = payloadString(payload, "ref")
	}
	if q == "" {
		q = payloadString(payload, "name")
	}
	if q == "" {
		q = payloadString(payload, "query")
	}
	res, err := repo.GetEntityDetail(ctx, realmRef, q)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	return res, nil
}

func (h *Handler) invokeMindEntitiesUpsert(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	var req noosphere.Entity
	if err := decodeIntoStruct(payload, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	if req.RealmID == "" {
		if rm := payloadString(payload, "realm"); rm != "" {
			req.RealmID = rm
		}
	}
	if req.RealmID != "" {
		req.RealmID = repo.ResolveRealmID(ctx, req.RealmID)
	}
	if req.SourceRef == "" {
		if ref := payloadString(payload, "ref"); ref != "" {
			req.SourceRef = ref
		}
	}
	if tone := payloadString(payload, "tone_profile"); tone != "" {
		if req.Attributes == nil {
			req.Attributes = map[string]any{}
		}
		req.Attributes["tone_profile"] = tone
	}
	saved, err := repo.UpsertEntity(ctx, req)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "entity", saved.RealmID)
	return map[string]any{"ok": true, "entity": saved}, nil
}

func (h *Handler) invokeMindEntitiesDelete(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	id := payloadString(payload, "id")
	if err := repo.DeleteEntity(ctx, id); err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "entity", "")
	return map[string]any{"ok": true, "deleted_id": id}, nil
}

func (h *Handler) invokeMindRelationsUpsert(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	var item noosphere.BatchRelationInput
	if err := decodeIntoStruct(payload, &item); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	if item.RealmID == "" {
		if rm := payloadString(payload, "realm"); rm != "" {
			item.RealmID = rm
		}
	}
	res, err := repo.BatchUpsert(ctx, noosphere.BatchRequest{
		DefaultRealmID: item.RealmID,
		Relations:      []noosphere.BatchRelationInput{item},
	})
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	if res.RelationsUpserted == 0 {
		msg := "failed to resolve from/to entities for relation"
		if len(res.Warnings) > 0 {
			msg = strings.Join(res.Warnings, "; ")
		}
		return nil, NewAgentApiError("invalid_input", msg)
	}
	h.publishNoosphereChanged(ctx, "relation", repo.ResolveRealmID(ctx, item.RealmID))
	return map[string]any{"ok": true, "relations_upserted": res.RelationsUpserted}, nil
}

func (h *Handler) invokeMindRelationsDelete(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	id := payloadString(payload, "id")
	if err := repo.DeleteRelation(ctx, id); err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "relation", "")
	return map[string]any{"ok": true, "deleted_id": id}, nil
}

func (h *Handler) invokeMindMemoriesList(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	realmRef := payloadString(payload, "realm_id")
	if realmRef == "" {
		realmRef = payloadString(payload, "realm")
	}
	realmID := repo.ResolveRealmID(ctx, realmRef)
	limit := 50
	if raw, ok := payload["limit"]; ok && raw != nil {
		if n, valid := parseLooseInt(raw); valid && n > 0 {
			limit = n
		}
	}
	items, err := repo.ListMemories(ctx, realmID, limit)
	if err != nil {
		return nil, err
	}
	kindFilter := strings.ToLower(strings.TrimSpace(payloadString(payload, "kind")))
	queryFilter := strings.ToLower(strings.TrimSpace(payloadString(payload, "query")))
	if queryFilter == "" {
		queryFilter = strings.ToLower(strings.TrimSpace(payloadString(payload, "q")))
	}
	filtered := make([]noosphere.Memory, 0, len(items))
	for _, it := range items {
		if kindFilter != "" && !strings.EqualFold(it.Kind, kindFilter) {
			continue
		}
		if queryFilter != "" {
			hay := strings.ToLower(it.Title + " " + it.Content + " " + strings.Join(it.Tags, " "))
			if !strings.Contains(hay, queryFilter) {
				continue
			}
		}
		filtered = append(filtered, it)
	}
	return map[string]any{"ok": true, "items": filtered, "total": len(filtered)}, nil
}
func (h *Handler) invokeMindMemoriesAdd(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	var req noosphere.CaptureRequest
	if err := decodeIntoStruct(payload, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	if req.RealmID == "" {
		req.RealmID = payloadString(payload, "realm")
	}
	if req.SourceRef == "" {
		if ref := payloadString(payload, "ref"); ref != "" {
			req.SourceRef = ref
		}
	}
	if req.SupersedesID == "" {
		if sup := payloadString(payload, "supersedes"); sup != "" {
			req.SupersedesID = sup
		}
	}
	if req.ScheduledDate == "" {
		if d := payloadString(payload, "date"); d != "" {
			req.ScheduledDate = d
		}
	}
	saved, err := repo.Capture(ctx, req)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "memory", saved.RealmID)
	return map[string]any{"ok": true, "memory": saved}, nil
}

func (h *Handler) invokeMindMemoriesDelete(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	id := payloadString(payload, "id")
	if id == "" {
		return nil, NewAgentApiError("invalid_input", "id is required")
	}
	if err := repo.DeleteMemory(ctx, id); err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "memory", "")
	return map[string]any{"ok": true, "deleted_id": id}, nil
}

func (h *Handler) invokeMindPrinciplesList(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	realmRef := payloadString(payload, "realm_id")
	if realmRef == "" {
		realmRef = payloadString(payload, "realm")
	}
	realmID := repo.ResolveRealmID(ctx, realmRef)
	items, err := repo.ListPrinciples(ctx, realmID, true)
	if err != nil {
		return nil, err
	}
	catFilter := strings.ToLower(strings.TrimSpace(payloadString(payload, "category")))
	filtered := make([]noosphere.Principle, 0, len(items))
	for _, it := range items {
		if catFilter != "" && !strings.EqualFold(it.Category, catFilter) {
			continue
		}
		filtered = append(filtered, it)
	}
	return map[string]any{"ok": true, "items": filtered, "total": len(filtered)}, nil
}
func (h *Handler) invokeMindPrinciplesUpsert(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	var req noosphere.Principle
	if err := decodeIntoStruct(payload, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	if req.RealmID == "" {
		req.RealmID = payloadString(payload, "realm")
	}
	if strings.EqualFold(strings.TrimSpace(req.RealmID), "universal") {
		req.RealmID = ""
	} else if req.RealmID != "" {
		req.RealmID = repo.ResolveRealmID(ctx, req.RealmID)
	}
	if _, ok := payload["active"]; !ok {
		req.Active = true
	}
	saved, err := repo.UpsertPrinciple(ctx, req)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "principle", saved.RealmID)
	return map[string]any{"ok": true, "principle": saved}, nil
}

func (h *Handler) invokeMindPrinciplesDelete(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	id := payloadString(payload, "id")
	if id == "" {
		return nil, NewAgentApiError("invalid_input", "id is required")
	}
	if err := repo.DeletePrinciple(ctx, id); err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "principle", "")
	return map[string]any{"ok": true, "deleted_id": id}, nil
}

func (h *Handler) invokeMindSchedule(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		return nil, mapNoosphereErr(err)
	}
	realmRef := payloadString(payload, "realm_id")
	if realmRef == "" {
		realmRef = payloadString(payload, "realm")
	}
	realmID := repo.ResolveRealmID(ctx, realmRef)
	days := 14
	if raw, ok := payload["days"]; ok && raw != nil {
		if n, valid := parseLooseInt(raw); valid && n > 0 {
			days = n
		}
	}
	if days > 90 {
		days = 90
	}
	items := repo.CollectCrossRealmScheduleHints(ctx, realmID, days)
	if items == nil {
		items = []noosphere.CrossRealmScheduleHint{}
	}
	return noosphere.ScheduleRadarResponse{
		OK:          true,
		RealmID:     realmID,
		Days:        days,
		Items:       items,
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
	}, nil
}

func (h *Handler) invokeMindProposalsList(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	realmRef := payloadString(payload, "realm_id")
	if realmRef == "" {
		realmRef = payloadString(payload, "realm")
	}
	realmID := repo.ResolveRealmID(ctx, realmRef)
	status := payloadString(payload, "status")
	if status == "" {
		status = "pending"
	}
	items, err := repo.ListProposals(ctx, realmID, status)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "items": items, "total": len(items)}, nil
}

func (h *Handler) invokeMindProposalsCreate(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		return nil, mapNoosphereErr(err)
	}
	realmRef := firstNonEmptyMindStr(payloadString(payload, "realm_id"), payloadString(payload, "realm"), "work")
	realmID := repo.ResolveRealmID(ctx, realmRef)
	if realmID == "" {
		realmID = "realm_work"
	}

	kind := strings.ToLower(strings.TrimSpace(payloadString(payload, "kind")))
	if kind == "" {
		kind = "memory"
	}
	switch kind {
	case "memory", "relation", "principle", "entity", "project_binding":
	default:
		return nil, NewAgentApiError("invalid_input", "kind must be one of memory, relation, principle, entity, project_binding")
	}

	title := strings.TrimSpace(payloadString(payload, "title"))
	if title == "" {
		return nil, NewAgentApiError("invalid_input", "title is required")
	}
	summary := strings.TrimSpace(payloadString(payload, "summary"))
	confidence := 0.82
	if rawConf, ok := payload["confidence"]; ok && rawConf != nil {
		if f, valid := parseLooseFloat(rawConf); valid && f > 0 {
			confidence = f
		}
	}
	dedupeKey := strings.TrimSpace(payloadString(payload, "dedupe_key"))

	propPayload := map[string]any{}
	if nested, ok := payload["payload"].(map[string]any); ok {
		for k, v := range nested {
			propPayload[k] = v
		}
	}
	propPayload["realm_id"] = realmID

	switch kind {
	case "project_binding":
		projectKey := strings.TrimSpace(payloadString(payload, "project_key"))
		projectID := strings.TrimSpace(payloadString(payload, "project_id"))
		projectName := strings.TrimSpace(payloadString(payload, "project_name"))
		workspace := strings.TrimSpace(payloadString(payload, "workspace"))
		tag := strings.TrimSpace(payloadString(payload, "tag"))
		if projectKey != "" {
			propPayload["project_key"] = projectKey
		}
		if projectID != "" {
			propPayload["project_id"] = projectID
		}
		if projectName != "" {
			propPayload["project_name"] = projectName
		}
		if workspace != "" {
			propPayload["workspace"] = workspace
		}
		if tag != "" {
			propPayload["tag"] = tag
		}
		if dedupeKey == "" {
			if keyHint := firstNonEmptyMindStr(projectKey, projectID, workspace, projectName); keyHint != "" {
				dedupeKey = fmt.Sprintf("proj_bind:%s:%s", realmID, strings.ToLower(keyHint))
			}
		}
	case "memory":
		propPayload["kind"] = firstNonEmptyMindStr(payloadString(payload, "memory_kind"), "decision")
		propPayload["title"] = title
		propPayload["content"] = firstNonEmptyMindStr(payloadString(payload, "content"), summary, title)
		propPayload["impact"] = firstNonEmptyMindStr(payloadString(payload, "impact"), "medium")
		if rawTags, ok := payload["tags"]; ok && rawTags != nil {
			if tags, tErr := parseStringListValue(rawTags, "tags"); tErr == nil && len(tags) > 0 {
				propPayload["tags"] = tags
			}
		}
	case "relation":
		fromID := firstNonEmptyMindStr(payloadString(payload, "from_id"), payloadString(payload, "from"))
		toID := firstNonEmptyMindStr(payloadString(payload, "to_id"), payloadString(payload, "to"))
		rel := firstNonEmptyMindStr(payloadString(payload, "rel"), "relates_to")
		label := strings.TrimSpace(payloadString(payload, "label"))
		if fromID != "" {
			propPayload["from_id"] = fromID
		}
		if toID != "" {
			propPayload["to_id"] = toID
		}
		propPayload["rel"] = rel
		if label != "" {
			propPayload["label"] = label
		}
		propPayload["note"] = firstNonEmptyMindStr(payloadString(payload, "note"), summary)
	case "principle":
		propPayload["category"] = firstNonEmptyMindStr(payloadString(payload, "category"), "heuristic")
		propPayload["title"] = title
		propPayload["statement"] = firstNonEmptyMindStr(payloadString(payload, "statement"), summary, title)
		if rat := strings.TrimSpace(payloadString(payload, "rationale")); rat != "" {
			propPayload["rationale"] = rat
		}
	case "entity":
		propPayload["kind"] = firstNonEmptyMindStr(payloadString(payload, "entity_kind"), "concept")
		propPayload["name"] = firstNonEmptyMindStr(payloadString(payload, "name"), title)
		propPayload["summary"] = summary
	}

	prov := noosphere.Provenance{
		SourceType:  firstNonEmptyMindStr(payloadString(payload, "source_type"), "agent"),
		SourceTitle: firstNonEmptyMindStr(payloadString(payload, "source_title"), title),
	}
	if callerAgent := strings.TrimSpace(payloadString(payload, "caller_agent_id")); callerAgent != "" {
		if callerSess := strings.TrimSpace(payloadString(payload, "caller_session_id")); callerSess != "" {
			prov.SourceID = callerAgent + "::" + callerSess
		}
	}

	saved, created, err := repo.EnqueueProposal(ctx, noosphere.Proposal{
		RealmID:    realmID,
		Kind:       kind,
		Title:      title,
		Summary:    summary,
		Confidence: confidence,
		DedupeKey:  dedupeKey,
		Payload:    propPayload,
		Provenance: prov,
	})
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	if created {
		h.publishNoosphereChanged(ctx, "proposal", saved.RealmID)
	}
	return map[string]any{
		"ok":       true,
		"created":  created,
		"proposal": saved,
	}, nil
}
func (h *Handler) invokeMindProposalsResolve(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	id := payloadString(payload, "id")
	action := payloadString(payload, "action")
	overrides, _ := payload["overrides"].(map[string]any)
	prop, committed, err := repo.ResolveProposal(ctx, id, action, overrides)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "proposal", prop.RealmID)
	return map[string]any{"ok": true, "proposal": prop, "committed": committed}, nil
}

func (h *Handler) invokeMindProposalsBatchResolve(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	var req noosphere.BatchResolveProposalsRequest
	if err := decodeIntoStruct(payload, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	if req.RealmID == "" {
		req.RealmID = payloadString(payload, "realm")
	}
	res, err := repo.ResolveProposalsBatch(ctx, req)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "proposal", repo.ResolveRealmID(ctx, req.RealmID))
	return res, nil
}

func (h *Handler) invokeMindBatch(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	var req noosphere.BatchRequest
	if err := decodeIntoStruct(payload, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	if req.DefaultRealmID == "" {
		req.DefaultRealmID = payloadString(payload, "realm")
	}
	res, err := repo.BatchUpsert(ctx, req)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "batch", repo.ResolveRealmID(ctx, req.DefaultRealmID))
	return res, nil
}

func (h *Handler) invokeMindCapsule(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	realmRef := payloadString(payload, "realm_id")
	if realmRef == "" {
		realmRef = payloadString(payload, "realm")
	}
	maxChars := 0
	if raw, ok := payload["max_chars"]; ok && raw != nil {
		if n, valid := parseLooseInt(raw); valid && n > 0 {
			maxChars = n
		}
	}
	var tags []string
	if rawTags, ok := payload["tags"]; ok && rawTags != nil {
		tags, _ = parseStringListValue(rawTags, "tags")
	}
	includeItems, _ := payload["include_items"].(bool)
	projName := payloadString(payload, "project")
	ws := payloadString(payload, "workspace")
	if realmRef == "" && len(tags) == 0 && (projName != "" || ws != "") && h.options.Store != nil {
		resolved := noosphere.ResolveProjectContextFromStore(ctx, h.options.Store, projName, projName, ws)
		if resolved.Matched {
			if projName == "" {
				projName = resolved.ProjectName
			}
			if ws == "" {
				ws = resolved.Workspace
			}
			tags = resolved.Tags
		}
	}
	res, err := repo.BuildMindCapsule(ctx, noosphere.CapsuleOptions{
		RealmID:      realmRef,
		ProjectName:  projName,
		ProjectTags:  tags,
		Workspace:    ws,
		Query:        payloadString(payload, "query"),
		MaxChars:     maxChars,
		IncludeItems: includeItems,
	})
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	return res, nil
}

func (h *Handler) invokeMindAssimilate(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	var req noosphere.AssimilateRequest
	if err := decodeIntoStruct(payload, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	if req.RealmID == "" {
		req.RealmID = payloadString(payload, "realm")
	}
	res, err := repo.Assimilate(ctx, req)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	if res.CreatedProposals > 0 {
		h.publishNoosphereChanged(ctx, "assimilate", res.RealmID)
	}
	return res, nil
}

func (h *Handler) invokeMindMirror(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	var req noosphere.MirrorRequest
	if err := decodeIntoStruct(payload, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	if req.RealmID == "" {
		req.RealmID = payloadString(payload, "realm")
	}
	res, err := repo.Mirror(ctx, h.getNoosphereHTTPClient(), req)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	if res.SavedMemory != nil {
		h.publishNoosphereChanged(ctx, "memory", res.SavedMemory.RealmID)
	}
	return res, nil
}

func (h *Handler) invokeMindLoops(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	realmRef := payloadString(payload, "realm_id")
	if realmRef == "" {
		realmRef = payloadString(payload, "realm")
	}
	res, err := repo.ComputeOpenLoops(ctx, realmRef)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	return res, nil
}

func (h *Handler) invokeMindLoopsResolve(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	var req noosphere.ResolveOpenLoopRequest
	if err := decodeIntoStruct(payload, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	if req.LoopID == "" {
		req.LoopID = payloadString(payload, "id")
	}
	if req.RealmID == "" {
		req.RealmID = payloadString(payload, "realm")
	}
	res, err := repo.ResolveOpenLoop(ctx, h.getNoosphereHTTPClient(), req)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "loops", repo.ResolveRealmID(ctx, req.RealmID))
	return res, nil
}

func (h *Handler) invokeMindBriefing(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	var req noosphere.GenerateBriefingRequest
	if err := decodeIntoStruct(payload, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	if req.RealmID == "" {
		req.RealmID = payloadString(payload, "realm")
	}
	if rawParts, ok := payload["participants"]; ok && rawParts != nil {
		if list, pErr := parseStringListValue(rawParts, "participants"); pErr == nil {
			req.Participants = list
		}
	}
	brief, err := repo.GenerateBattleBriefing(ctx, h.getNoosphereHTTPClient(), req)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "briefing", brief.RealmID)
	return map[string]any{"ok": true, "briefing": brief}, nil
}

func (h *Handler) invokeMindBriefingPublish(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	var req noosphere.PublishBriefingRequest
	if err := decodeIntoStruct(payload, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	if req.RealmID == "" {
		req.RealmID = payloadString(payload, "realm")
	}
	brief, err := repo.PublishBattleBriefing(ctx, req)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "briefing", brief.RealmID)
	return map[string]any{"ok": true, "briefing": brief}, nil
}

func (h *Handler) invokeMindCouncil(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	var req noosphere.CouncilDeliberateRequest
	if err := decodeIntoStruct(payload, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	if req.RealmID == "" {
		req.RealmID = payloadString(payload, "realm")
	}
	run, err := repo.DeliberateCouncil(ctx, h.getNoosphereHTTPClient(), req)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "council", run.RealmID)
	return map[string]any{"ok": true, "run": run}, nil
}

func (h *Handler) invokeMindDecisionsList(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	realmRef := payloadString(payload, "realm_id")
	if realmRef == "" {
		realmRef = payloadString(payload, "realm")
	}
	status := payloadString(payload, "status")
	items, err := repo.ListDecisions(ctx, realmRef, status)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	due, _ := repo.ListDecisions(ctx, realmRef, "due")
	stats, _ := repo.ComputeDecisionStats(ctx, realmRef)
	return noosphere.DecisionsResponse{
		OK:      true,
		RealmID: repo.ResolveRealmID(ctx, realmRef),
		Items:   items,
		Due:     due,
		Stats:   stats,
	}, nil
}

func (h *Handler) invokeMindDecisionsLog(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	var req noosphere.CreateDecisionRequest
	if err := decodeIntoStruct(payload, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	if req.RealmID == "" {
		req.RealmID = payloadString(payload, "realm")
	}
	rec, err := repo.CreateDecision(ctx, req)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "decision", rec.RealmID)
	return map[string]any{"ok": true, "decision": rec}, nil
}

func (h *Handler) invokeMindDecisionsCalibrate(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	id := payloadString(payload, "id")
	if id == "" {
		id = payloadString(payload, "decision_id")
	}
	if id == "" {
		return nil, NewAgentApiError("invalid_input", "id is required")
	}
	var req noosphere.CalibrateDecisionRequest
	if err := decodeIntoStruct(payload, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	rec, updatedPrinciples, err := repo.CalibrateDecision(ctx, id, req)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "decision", rec.RealmID)
	return map[string]any{
		"ok":                 true,
		"decision":           rec,
		"updated_principles": updatedPrinciples,
	}, nil
}

func (h *Handler) invokeMindPreFlightList(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	realmRef := payloadString(payload, "realm_id")
	if realmRef == "" {
		realmRef = payloadString(payload, "realm")
	}
	status := payloadString(payload, "status")
	if status == "" {
		status = "pending"
	}
	items, err := repo.ListPreFlightPacks(ctx, realmRef, status)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	if rawLimit, ok := payload["limit"]; ok && rawLimit != nil {
		if n, valid := parseLooseInt(rawLimit); valid && n > 0 && len(items) > n {
			items = items[:n]
		}
	}
	return map[string]any{"ok": true, "items": items, "total": len(items)}, nil
}

func (h *Handler) invokeMindPreFlightResolve(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	id := payloadString(payload, "id")
	if id == "" {
		return nil, NewAgentApiError("invalid_input", "id is required")
	}
	req := noosphere.PreFlightActionRequest{
		Action:     payloadString(payload, "action"),
		Note:       payloadString(payload, "note"),
		OptionID:   payloadString(payload, "option_id"),
		UserInput:  payloadString(payload, "user_input"),
		UserReason: payloadString(payload, "user_reason"),
	}
	if rawFV, ok := payload["form_values"].(map[string]any); ok && len(rawFV) > 0 {
		fv := make(map[string]string, len(rawFV))
		for k, v := range rawFV {
			ck := strings.TrimSpace(k)
			if ck == "" || v == nil {
				continue
			}
			cv := strings.TrimSpace(fmt.Sprint(v))
			if cv != "" {
				fv[ck] = cv
			}
		}
		if len(fv) > 0 {
			req.FormValues = fv
		}
	}
	if retry, ok := payload["retry_only"].(bool); ok {
		req.RetryOnly = retry
	}
	updated, execOK, err := repo.ActOnTicket(ctx, id, req)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "preflight", updated.RealmID)
	return map[string]any{"ok": true, "execution_ok": execOK, "pack": updated}, nil
}

func (h *Handler) invokeMindPreFlightReevaluate(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	id := payloadString(payload, "id")
	if id == "" {
		return nil, NewAgentApiError("invalid_input", "id is required")
	}
	req := noosphere.ReevaluatePreFlightRequest{
		Mode:       payloadString(payload, "mode"),
		ProviderID: payloadString(payload, "provider_id"),
		Model:      payloadString(payload, "model"),
	}
	if v, ok := payload["allow_external_llm"].(bool); ok {
		req.AllowExternalLLM = v
	}
	if v, ok := payload["refresh_detail"].(bool); ok {
		req.RefreshDetail = v
	}
	updated, err := repo.ReevaluatePreFlightPack(ctx, id, req)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "preflight", updated.RealmID)
	return map[string]any{"ok": true, "pack": updated}, nil
}

func (h *Handler) invokeMindCasesReset(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	realmRef := payloadString(payload, "realm_id")
	if realmRef == "" {
		realmRef = payloadString(payload, "realm")
	}
	mountID := payloadString(payload, "mount_id")
	connectorID := payloadString(payload, "connector_id")
	removed, err := repo.ResetDecisionCases(ctx, realmRef, mountID, connectorID)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "preflight", repo.ResolveRealmID(ctx, realmRef))
	h.publishNoosphereChanged(ctx, "mount", repo.ResolveRealmID(ctx, realmRef))
	return map[string]any{
		"ok":       true,
		"realm_id": repo.ResolveRealmID(ctx, realmRef),
		"removed":  removed,
	}, nil
}

func (h *Handler) invokeMindCasesList(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	realmRef := payloadString(payload, "realm_id")
	if realmRef == "" {
		realmRef = payloadString(payload, "realm")
	}
	mountID := payloadString(payload, "mount_id")
	limit := 50
	if rawLimit, ok := payload["limit"]; ok && rawLimit != nil {
		if n, valid := parseLooseInt(rawLimit); valid && n > 0 {
			limit = n
		}
	}
	items, err := repo.ListDecisionCases(ctx, realmRef, mountID, limit)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	overridden := 0
	agreed := 0
	for _, c := range items {
		if c.Agreed {
			agreed++
		} else {
			overridden++
		}
	}
	return map[string]any{
		"ok":         true,
		"realm_id":   repo.ResolveRealmID(ctx, realmRef),
		"items":      items,
		"total":      len(items),
		"agreed":     agreed,
		"overridden": overridden,
	}, nil
}

func (h *Handler) invokeMindMountsList(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	realmRef := payloadString(payload, "realm_id")
	if realmRef == "" {
		realmRef = payloadString(payload, "realm")
	}
	items, err := repo.ListToolMounts(ctx, realmRef)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	return map[string]any{
		"ok":       true,
		"realm_id": repo.ResolveRealmID(ctx, realmRef),
		"items":    items,
		"total":    len(items),
	}, nil
}

func (h *Handler) invokeMindPreFlightReconcile(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	realmRef := payloadString(payload, "realm_id")
	if realmRef == "" {
		realmRef = payloadString(payload, "realm")
	}
	source := payloadString(payload, "source")
	note := payloadString(payload, "note")
	var active []string
	if raw, ok := payload["active_keywords"]; ok && raw != nil {
		active, _ = parseStringListValue(raw, "active_keywords")
	}
	dismissed, err := repo.ReconcilePreFlightPacks(ctx, realmRef, source, active, note)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	if dismissed > 0 {
		h.publishNoosphereChanged(ctx, "preflight", repo.ResolveRealmID(ctx, realmRef))
	}
	return map[string]any{"ok": true, "dismissed": dismissed}, nil
}

func (h *Handler) invokeMindDream(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	var req noosphere.DreamRunRequest
	if err := decodeIntoStruct(payload, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	if req.RealmID == "" {
		req.RealmID = payloadString(payload, "realm")
	}
	run, err := repo.RunDreamCycle(ctx, h.getNoosphereHTTPClient(), req)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "dream", run.RealmID)
	return map[string]any{"ok": true, "run": run}, nil
}

// ==================== V4 100x Noosphere Capabilities ====================

func (h *Handler) invokeMindGraphRAG(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	var req noosphere.GraphRAGRequest
	if err := decodeIntoStruct(payload, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	if req.RealmID == "" {
		req.RealmID = payloadString(payload, "realm")
	}
	if req.Query == "" {
		req.Query = payloadString(payload, "q")
	}
	return repo.HybridSearch(ctx, req)
}

func (h *Handler) invokeMindEntityPulse(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	realmRef := payloadString(payload, "realm_id")
	if realmRef == "" {
		realmRef = payloadString(payload, "realm")
	}
	q := payloadString(payload, "entity_id")
	if q == "" {
		q = payloadString(payload, "id")
	}
	if q == "" {
		q = payloadString(payload, "ref")
	}
	if q == "" {
		q = payloadString(payload, "name")
	}
	if q == "" {
		q = payloadString(payload, "query")
	}
	if q == "" {
		return nil, NewAgentApiError("invalid_input", "entity_id, ref, or name is required")
	}
	pulse, err := repo.ComputeEntityPulseInRealm(ctx, realmRef, q)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	return map[string]any{"ok": true, "pulse": pulse}, nil
}

func (h *Handler) invokeMindDomino(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	var req noosphere.DominoRequest
	if err := decodeIntoStruct(payload, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	if req.RealmID == "" {
		req.RealmID = payloadString(payload, "realm")
	}
	if req.EntityID == "" {
		req.EntityID = payloadString(payload, "id")
	}
	if req.EntityID == "" {
		req.EntityID = payloadString(payload, "ref")
	}
	if req.EntityID == "" {
		req.EntityID = payloadString(payload, "name")
	}
	resp, err := repo.SimulateDomino(ctx, req)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	return resp, nil
}
func (h *Handler) invokeMindReflexList(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	realmRef := payloadString(payload, "realm_id")
	if realmRef == "" {
		realmRef = payloadString(payload, "realm")
	}
	orders, err := repo.ListStandingOrders(ctx, realmRef)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	logs, _ := repo.ListReflexLogsByRealm(ctx, realmRef, 20)
	return map[string]any{"ok": true, "orders": orders, "logs": logs}, nil
}

func (h *Handler) invokeMindReflexRun(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	id := payloadString(payload, "id")
	if id == "" {
		id = payloadString(payload, "order_id")
	}
	if id == "" {
		return nil, NewAgentApiError("invalid_input", "order_id is required")
	}
	logEntry, err := repo.RunStandingOrderNow(ctx, id, h.getNoosphereIMSender(), h.getNoosphereDelegator())
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "reflex_log", logEntry.RealmID)
	return map[string]any{"ok": true, "log": logEntry}, nil
}

func (h *Handler) invokeMindGhostwrite(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	var req noosphere.GhostwriteRequest
	if err := decodeIntoStruct(payload, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	if req.RealmID == "" {
		req.RealmID = payloadString(payload, "realm")
	}
	resp, err := repo.DraftGhostwrite(ctx, h.getNoosphereHTTPClient(), req, h.getNoosphereIMSender())
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	return resp, nil
}

func (h *Handler) invokeMindStyleSamplesList(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	realmRef := payloadString(payload, "realm_id")
	if realmRef == "" {
		realmRef = payloadString(payload, "realm")
	}
	target := payloadString(payload, "target")
	if target == "" {
		target = payloadString(payload, "target_name")
	}
	items, err := repo.ListVoiceSamples(ctx, realmRef, target)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	return map[string]any{"ok": true, "items": items, "total": len(items)}, nil
}

func (h *Handler) invokeMindStyleSamplesAdd(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	var req noosphere.VoiceSample
	if err := decodeIntoStruct(payload, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	if req.RealmID == "" {
		req.RealmID = payloadString(payload, "realm")
	}
	if req.SampleText == "" {
		req.SampleText = payloadString(payload, "text")
	}
	if req.TargetName == "" {
		req.TargetName = payloadString(payload, "target")
	}
	if req.AudienceRole == "" {
		req.AudienceRole = payloadString(payload, "role")
	}
	saved, err := repo.AddVoiceSample(ctx, req)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "style_sample", saved.RealmID)
	return map[string]any{"ok": true, "sample": saved}, nil
}

func (h *Handler) invokeMindStyleSamplesDelete(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	id := payloadString(payload, "id")
	if err := repo.DeleteVoiceSample(ctx, id); err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "style_sample", "")
	return map[string]any{"ok": true, "deleted_id": id}, nil
}

func (h *Handler) invokeMindSayDoGap(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	realmRef := payloadString(payload, "realm_id")
	if realmRef == "" {
		realmRef = payloadString(payload, "realm")
	}
	days := 14
	if rawDays, ok := payload["days"]; ok && rawDays != nil {
		if n, valid := parseLooseInt(rawDays); valid && n > 0 {
			days = n
		}
	}
	return repo.ComputeSayDoGap(ctx, realmRef, days)
}

func (h *Handler) invokeMindWarRoom(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	var req noosphere.LaunchWarRoomRequest
	if err := decodeIntoStruct(payload, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	if req.RealmID == "" {
		req.RealmID = payloadString(payload, "realm")
	}
	if strings.TrimSpace(req.Objective) == "" {
		items, err := repo.ListWarRoomMissions(ctx, req.RealmID, 12)
		if err != nil {
			return nil, mapNoosphereErr(err)
		}
		return map[string]any{"ok": true, "missions": items}, nil
	}
	mission, err := repo.LaunchWarRoomMission(ctx, req, h.getNoosphereDelegator(), h.getNoosphereIMSender())
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "warroom", mission.RealmID)
	return map[string]any{"ok": true, "mission": mission}, nil
}

func (h *Handler) invokeMindCoPilot(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	var req noosphere.MeetingCoPilotRequest
	if err := decodeIntoStruct(payload, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	if req.RealmID == "" {
		req.RealmID = payloadString(payload, "realm")
	}
	return repo.EvaluateMeetingUtterance(ctx, req)
}

func (h *Handler) callerSessionContext(ctx context.Context, payload map[string]any) (workspace, projectName, projectID string) {
	if h == nil || h.options.Store == nil {
		return "", "", ""
	}
	agentID := payloadString(payload, "caller_agent_id")
	sessionID := payloadString(payload, "caller_session_id")
	if agentID == "" || sessionID == "" {
		return "", "", ""
	}
	sess, err := h.options.Store.GetSession(ctx, agentID, sessionID)
	if err != nil || sess == nil {
		return "", "", ""
	}
	ws, _ := sess["workspace"].(string)
	pName, _ := sess["project_name"].(string)
	pID, _ := sess["project_id"].(string)
	return strings.TrimSpace(ws), strings.TrimSpace(pName), strings.TrimSpace(pID)
}

func (h *Handler) invokeMindRecall(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	var req noosphere.RecallRequest
	if err := decodeIntoStruct(payload, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	if req.Query == "" {
		req.Query = firstNonEmptyMindStr(payloadString(payload, "q"), payloadString(payload, "text"))
	}
	if req.RealmID == "" {
		req.RealmID = payloadString(payload, "realm")
	}
	if req.ProjectKey == "" {
		req.ProjectKey = payloadString(payload, "project")
	}
	if rawLim, ok := payload["limit"]; ok && rawLim != nil {
		if n, valid := parseLooseInt(rawLim); valid && n > 0 {
			req.Limit = n
		}
	}
	if strings.TrimSpace(req.Query) == "" {
		return nil, NewAgentApiError("invalid_input", "query is required")
	}

	// Auto-infer caller workspace & project when caller omitted both realm and project/workspace.
	if req.RealmID == "" && req.ProjectKey == "" && req.Workspace == "" {
		ws, pName, pID := h.callerSessionContext(ctx, payload)
		if ws != "" {
			req.Workspace = ws
		}
		if pName != "" {
			req.ProjectKey = pName
		} else if pID != "" {
			req.ProjectKey = pID
		}
	}

	resp, err := repo.Recall(ctx, req)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	return resp, nil
}

func (h *Handler) invokeMindKnowledgeList(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	filter := noosphere.KnowledgeFilter{
		RealmID:    firstNonEmptyMindStr(payloadString(payload, "realm_id"), payloadString(payload, "realm")),
		ProjectKey: firstNonEmptyMindStr(payloadString(payload, "project_key"), payloadString(payload, "project")),
		Kind:       payloadString(payload, "kind"),
		Status:     payloadString(payload, "status"),
		Query:      firstNonEmptyMindStr(payloadString(payload, "query"), payloadString(payload, "q")),
	}
	if rawLim, ok := payload["limit"]; ok && rawLim != nil {
		if n, valid := parseLooseInt(rawLim); valid && n > 0 {
			filter.Limit = n
		}
	}
	items, err := repo.ListKnowledge(ctx, filter)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	return map[string]any{"ok": true, "items": items, "total": len(items)}, nil
}

func (h *Handler) invokeMindKnowledgeGet(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	key := firstNonEmptyMindStr(
		payloadString(payload, "id"),
		payloadString(payload, "topic_key"),
		payloadString(payload, "topic"),
	)
	if key == "" {
		return nil, NewAgentApiError("invalid_input", "id or topic is required")
	}
	item, err := repo.GetKnowledge(ctx, key)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	return map[string]any{"ok": true, "item": item}, nil
}

func (h *Handler) invokeMindKnowledgeUpsert(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	var req noosphere.KnowledgeItem
	if err := decodeIntoStruct(payload, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}
	explicitRealm := firstNonEmptyMindStr(payloadString(payload, "realm_id"), payloadString(payload, "realm"))
	explicitProject := firstNonEmptyMindStr(payloadString(payload, "project_key"), payloadString(payload, "project"))
	req.RealmID = explicitRealm
	req.ProjectKey = explicitProject
	if req.TopicKey == "" {
		req.TopicKey = payloadString(payload, "topic")
	}
	if req.L0Summary == "" {
		req.L0Summary = payloadString(payload, "summary")
	}
	if req.L1Overview == "" {
		req.L1Overview = payloadString(payload, "overview")
	}
	if req.Body == "" {
		req.Body = payloadString(payload, "content")
	}
	if req.SupersedesID == "" {
		req.SupersedesID = payloadString(payload, "supersedes")
	}
	if rawTags, ok := payload["tags"]; ok && rawTags != nil {
		if tags, tErr := parseStringListValue(rawTags, "tags"); tErr == nil {
			req.Tags = tags
		}
	}

	// Infer Realm (and ProjectKey if both were omitted) from verified caller session or project context.
	if explicitRealm == "" && h.options.Store != nil {
		ws, pName, pID := h.callerSessionContext(ctx, payload)
		if explicitProject != "" {
			projCtx := noosphere.ResolveProjectContextFromStore(ctx, h.options.Store, explicitProject, explicitProject, ws)
			if rm, ok := repo.ResolveRealmForProject(ctx, projCtx.ProjectName, projCtx.Tags, projCtx.Workspace); ok {
				req.RealmID = rm.ID
			}
		} else if ws != "" || pName != "" || pID != "" {
			projCtx := noosphere.ResolveProjectContextFromStore(ctx, h.options.Store, pName, pID, ws)
			if rm, ok := repo.ResolveRealmForProject(ctx, projCtx.ProjectName, projCtx.Tags, projCtx.Workspace); ok {
				req.RealmID = rm.ID
			}
			if req.ProjectKey == "" {
				if projCtx.ProjectName != "" {
					req.ProjectKey = projCtx.ProjectName
				} else if pName != "" {
					req.ProjectKey = pName
				}
			}
		}
	}
	if req.Provenance.SourceType == "" {
		req.Provenance.SourceType = "agent"
	}

	saved, err := repo.UpsertKnowledge(ctx, req)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "knowledge", saved.RealmID)
	return map[string]any{"ok": true, "item": saved}, nil
}

func (h *Handler) invokeMindKnowledgeStatus(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	id := firstNonEmptyMindStr(
		payloadString(payload, "id"),
		payloadString(payload, "topic_key"),
		payloadString(payload, "topic"),
	)
	if id == "" {
		return nil, NewAgentApiError("invalid_input", "id or topic is required")
	}
	status := payloadString(payload, "status")
	verify, _ := payload["verify"].(bool)
	saved, err := repo.SetKnowledgeStatus(ctx, id, status, verify)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "knowledge", saved.RealmID)
	return map[string]any{"ok": true, "item": saved}, nil
}

func (h *Handler) invokeMindKnowledgeDelete(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	id := payloadString(payload, "id")
	if id == "" {
		return nil, NewAgentApiError("invalid_input", "id is required")
	}
	if err := repo.DeleteKnowledge(ctx, id); err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "knowledge", "")
	return map[string]any{"ok": true, "deleted_id": id}, nil
}
