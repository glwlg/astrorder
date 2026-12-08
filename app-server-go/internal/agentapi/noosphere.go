package agentapi

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"astrorder.dev/app-server/internal/noosphere"
)

func (h *Handler) noosphereRepo() *noosphere.Repository {
	h.noosphereMu.Lock()
	defer h.noosphereMu.Unlock()
	if h.noosphere == nil {
		h.noosphere = noosphere.NewRepository(h.options.Store, nil)
	}
	return h.noosphere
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
	saved, err := repo.Capture(ctx, req)
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "memory", saved.RealmID)
	return map[string]any{"ok": true, "memory": saved}, nil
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
	res, err := repo.Mirror(ctx, nil, req)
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
	res, err := repo.ResolveOpenLoop(ctx, nil, req)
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
	brief, err := repo.GenerateBattleBriefing(ctx, nil, req)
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
	run, err := repo.DeliberateCouncil(ctx, nil, req)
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
	return map[string]any{"ok": true, "items": items, "total": len(items)}, nil
}

func (h *Handler) invokeMindPreFlightResolve(ctx context.Context, payload map[string]any) (any, error) {
	repo := h.noosphereRepo()
	id := payloadString(payload, "id")
	if id == "" {
		return nil, NewAgentApiError("invalid_input", "id is required")
	}
	action := payloadString(payload, "action")
	note := payloadString(payload, "note")
	updated, err := repo.ActOnPreFlightPack(ctx, id, noosphere.PreFlightActionRequest{
		Action: action,
		Note:   note,
	})
	if err != nil {
		return nil, mapNoosphereErr(err)
	}
	h.publishNoosphereChanged(ctx, "preflight", updated.RealmID)
	return map[string]any{"ok": true, "pack": updated}, nil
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
	run, err := repo.RunDreamCycle(ctx, nil, req)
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
	id := payloadString(payload, "entity_id")
	if id == "" {
		id = payloadString(payload, "id")
	}
	if id == "" {
		return nil, NewAgentApiError("invalid_input", "entity_id is required")
	}
	pulse, err := repo.ComputeEntityPulse(ctx, id)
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
	logs, _ := repo.ListReflexLogs(ctx, 20)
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
	logEntry, err := repo.RunStandingOrderNow(ctx, id, nil, nil)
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
	resp, err := repo.DraftGhostwrite(ctx, nil, req, nil)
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
	if rawDays, ok := payload["days"].(float64); ok && int(rawDays) > 0 {
		days = int(rawDays)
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
	mission, err := repo.LaunchWarRoomMission(ctx, req, nil, nil)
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
