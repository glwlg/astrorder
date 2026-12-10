package noosphere

import (
	"context"
	"fmt"
	"strings"
)

// BatchUpsert executes an atomic-style, idempotent bulk upsert of identity, realms,
// entities, relations, principles, and memories. Designed specifically so Agents can
// migrate rich existing knowledge bases into Noosphere in one clean, reliable call.
func (r *Repository) BatchUpsert(ctx context.Context, req BatchRequest) (BatchResponse, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return BatchResponse{}, err
	}

	resp := BatchResponse{
		OK:     true,
		RefMap: map[string]string{},
	}

	// 1. Optional identity update
	if req.Identity != nil {
		if _, err := r.SaveIdentity(ctx, *req.Identity); err != nil {
			resp.Warnings = append(resp.Warnings, "identity: "+err.Error())
		} else {
			resp.IdentityUpdated = true
		}
	}

	// 2. Realms
	for _, rm := range req.Realms {
		if strings.TrimSpace(rm.Name) == "" {
			continue
		}
		if _, err := r.UpsertRealm(ctx, rm); err != nil {
			resp.Warnings = append(resp.Warnings, fmt.Sprintf("realm %q: %v", rm.Name, err))
			continue
		}
		resp.RealmsUpserted++
	}

	defaultRealm := r.ResolveRealmID(ctx, req.DefaultRealmID)
	if defaultRealm == "" {
		defaultRealm = "realm_work"
	}
	resp.RealmID = defaultRealm

	// Build lookup maps (symbolic ref / existing source_ref / entity ID / lowercase name -> native ID)
	existingEntities, _ := r.ListEntities(ctx, "")
	lookup := map[string]string{}
	for _, e := range existingEntities {
		lookup[e.ID] = e.ID
		if e.SourceRef != "" {
			lookup[e.SourceRef] = e.ID
		}
		lookup[strings.ToLower(strings.TrimSpace(e.RealmID)+"|"+strings.TrimSpace(e.Name))] = e.ID
		lookup[strings.ToLower(strings.TrimSpace(e.Name))] = e.ID
	}

	// 3. Entities
	for _, item := range req.Entities {
		name := strings.TrimSpace(item.Name)
		if name == "" {
			continue
		}
		realmID := defaultRealm
		if strings.TrimSpace(item.RealmID) != "" {
			realmID = r.ResolveRealmID(ctx, item.RealmID)
		}
		sourceRef := strings.TrimSpace(item.SourceRef)
		if sourceRef == "" && strings.TrimSpace(item.Ref) != "" {
			sourceRef = strings.TrimSpace(item.Ref)
		}
		saved, err := r.UpsertEntity(ctx, Entity{
			ID:                strings.TrimSpace(item.ID),
			RealmID:           realmID,
			Kind:              item.Kind,
			Name:              name,
			Aliases:           item.Aliases,
			Summary:           item.Summary,
			Status:            item.Status,
			Importance:        item.Importance,
			IsSelf:            item.IsSelf,
			Attributes:        item.Attributes,
			Tags:              item.Tags,
			LinkedProject:     item.LinkedProject,
			LinkedSessionKeys: item.LinkedSessionKeys,
			LinkedPaths:       item.LinkedPaths,
			SourceRef:         sourceRef,
		})
		if err != nil {
			resp.Warnings = append(resp.Warnings, fmt.Sprintf("entity %q: %v", name, err))
			continue
		}
		resp.EntitiesUpserted++
		resp.Entities = append(resp.Entities, BatchEntitySummary{
			ID:      saved.ID,
			Name:    saved.Name,
			RealmID: saved.RealmID,
		})
		lookup[saved.ID] = saved.ID
		lookup[strings.ToLower(realmID+"|"+saved.Name)] = saved.ID
		lookup[strings.ToLower(saved.Name)] = saved.ID
		if saved.SourceRef != "" {
			lookup[saved.SourceRef] = saved.ID
		}
		if ref := strings.TrimSpace(item.Ref); ref != "" {
			lookup[ref] = saved.ID
			resp.RefMap[ref] = saved.ID
		}
	}

	resolveEntityRef := func(realmID, raw string) string {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return ""
		}
		if id, ok := lookup[raw]; ok {
			return id
		}
		if id, ok := lookup[strings.ToLower(realmID+"|"+raw)]; ok {
			return id
		}
		if id, ok := lookup[strings.ToLower(raw)]; ok {
			return id
		}
		return ""
	}

	// 4. Relations
	for _, item := range req.Relations {
		realmID := defaultRealm
		if strings.TrimSpace(item.RealmID) != "" {
			realmID = r.ResolveRealmID(ctx, item.RealmID)
		}
		fromRaw := strings.TrimSpace(item.FromID)
		if fromRaw == "" {
			fromRaw = strings.TrimSpace(item.From)
		}
		toRaw := strings.TrimSpace(item.ToID)
		if toRaw == "" {
			toRaw = strings.TrimSpace(item.To)
		}
		fromID := resolveEntityRef(realmID, fromRaw)
		toID := resolveEntityRef(realmID, toRaw)
		if fromID == "" || toID == "" {
			resp.Warnings = append(resp.Warnings, fmt.Sprintf("relation %q -> %q (%s): unresolved entity ref", fromRaw, toRaw, item.Rel))
			continue
		}
		label := strings.TrimSpace(item.Label)
		if label == "" {
			label = humanizeRelationLabel(item.Rel)
		}
		_, err := r.UpsertRelation(ctx, Relation{
			ID:        strings.TrimSpace(item.ID),
			RealmID:   realmID,
			FromID:    fromID,
			ToID:      toID,
			Rel:       item.Rel,
			Label:     label,
			Weight:    item.Weight,
			Note:      item.Note,
			Since:     item.Since,
			Until:     item.Until,
			SourceRef: item.SourceRef,
		})
		if err != nil {
			resp.Warnings = append(resp.Warnings, fmt.Sprintf("relation %s->%s: %v", fromRaw, toRaw, err))
			continue
		}
		resp.RelationsUpserted++
	}

	// 5. Principles
	for _, item := range req.Principles {
		if strings.TrimSpace(item.Title) == "" && strings.TrimSpace(item.Statement) == "" {
			continue
		}
		if strings.TrimSpace(item.RealmID) != "" && !strings.EqualFold(strings.TrimSpace(item.RealmID), "universal") {
			item.RealmID = r.ResolveRealmID(ctx, item.RealmID)
		} else if strings.EqualFold(strings.TrimSpace(item.RealmID), "universal") {
			item.RealmID = ""
		}
		if !item.Active {
			// Default newly imported principles to active unless explicitly deactivated later
			item.Active = true
		}
		if _, err := r.UpsertPrinciple(ctx, item); err != nil {
			resp.Warnings = append(resp.Warnings, fmt.Sprintf("principle %q: %v", item.Title, err))
			continue
		}
		resp.PrinciplesUpserted++
	}

	// 6. Memories
	allEntities, _ := r.ListEntities(ctx, "")
	for _, item := range req.Memories {
		if strings.TrimSpace(item.Title) == "" && strings.TrimSpace(item.Content) == "" {
			continue
		}
		realmID := defaultRealm
		if strings.TrimSpace(item.RealmID) != "" {
			realmID = r.ResolveRealmID(ctx, item.RealmID)
		}
		resolvedIDs := make([]string, 0, len(item.EntityIDs)+len(item.EntityRefs))
		for _, id := range item.EntityIDs {
			if rID := resolveEntityRef(realmID, id); rID != "" {
				resolvedIDs = append(resolvedIDs, rID)
			}
		}
		for _, ref := range item.EntityRefs {
			if rID := resolveEntityRef(realmID, ref); rID != "" {
				resolvedIDs = append(resolvedIDs, rID)
			}
		}
		if len(resolvedIDs) == 0 {
			realmEnts := make([]Entity, 0)
			for _, e := range allEntities {
				if e.RealmID == realmID {
					realmEnts = append(realmEnts, e)
				}
			}
			resolvedIDs = matchMentionedEntityIDs(item.Title+" "+item.Content, realmEnts)
		}
		prov := item.Provenance
		if strings.TrimSpace(prov.SourceType) == "" {
			prov.SourceType = "agent"
		}
		supersedes := strings.TrimSpace(item.SupersedesID)
		if supersedes == "" {
			supersedes = strings.TrimSpace(item.SupersedesRef)
		}
		if _, err := r.AddMemory(ctx, Memory{
			ID:               strings.TrimSpace(item.ID),
			RealmID:          realmID,
			Kind:             item.Kind,
			Title:            item.Title,
			Content:          item.Content,
			Impact:           item.Impact,
			Status:           item.Status,
			SupersedesID:     supersedes,
			SupersededReason: item.SupersededReason,
			OccurredAt:       item.OccurredAt,
			ScheduledDate:    item.ScheduledDate,
			TimeRange:        item.TimeRange,
			TimeBlocking:     item.TimeBlocking,
			EntityIDs:        resolvedIDs,
			Tags:             item.Tags,
			Provenance:       prov,
			Pinned:           item.Pinned,
			SourceRef:        item.SourceRef,
		}); err != nil {
			resp.Warnings = append(resp.Warnings, fmt.Sprintf("memory %q: %v", item.Title, err))
			continue
		}
		resp.MemoriesUpserted++
	}

	// 7. Optional L2 Knowledge items
	// Preserve universal cross-realm items (realm_id == "") unless req.DefaultRealmID was explicitly provided.
	explicitDefaultRealm := ""
	if rawDef := strings.TrimSpace(req.DefaultRealmID); rawDef != "" && !strings.EqualFold(rawDef, "universal") {
		explicitDefaultRealm = defaultRealm
	}
	for _, item := range req.Knowledge {
		if strings.TrimSpace(item.Title) == "" && strings.TrimSpace(item.Body) == "" && strings.TrimSpace(item.L0Summary) == "" {
			continue
		}
		rawRealm := strings.TrimSpace(item.RealmID)
		if strings.EqualFold(rawRealm, "universal") {
			item.RealmID = ""
		} else if rawRealm != "" {
			item.RealmID = r.ResolveRealmID(ctx, rawRealm)
		} else {
			item.RealmID = explicitDefaultRealm
		}
		if _, err := r.UpsertKnowledge(ctx, item); err != nil {
			resp.Warnings = append(resp.Warnings, fmt.Sprintf("knowledge %q: %v", item.Title, err))
			continue
		}
		resp.KnowledgeUpserted++
	}

	return resp, nil
}

func humanizeRelationLabel(rel string) string {
	m := map[string]string{
		"pm":                      "担任 PM",
		"pm_owner":                "主责 PM",
		"ops_a":                   "运维 A 岗",
		"ops_b":                   "运维 B 岗",
		"ops_a_transition":        "过渡期 A 岗",
		"ops_middleware":          "中间件运维",
		"arch_dev_owner":          "架构研发主责",
		"resource_and_perm_owner": "资源权限把口",
		"reports_to":              "向上汇报",
		"team_lead":               "团队负责",
		"squad_lead":              "小组长",
		"squad_member":            "小组成员",
		"builds":                  "承建实施",
		"maintains":               "维护集群",
		"business_decision_maker": "业务拍板",
		"tech_liaison_dg_group":   "技术对接",
		"depends_on":              "强依赖",
		"integrates_with":         "系统集成",
		"maps_to":                 "对应项目",
		"security_review_partner": "安全联防",
		"db_review_partner":       "库中间件联防",
		"biz_sync_partner":        "业务系统联防",
		"pilot_enterprise":        "试点子企业",
		"invests_in":              "投资标的",
		"strategy_for":            "策略指导",
		"family_of":               "家人",
		"collaborates_with":       "协同合作",
		"owns":                    "主导负责",
		"manages":                 "管理",
		"mentors":                 "指导培养",
		"risk_on":                 "风险关联",
	}
	if v, ok := m[strings.ToLower(strings.TrimSpace(rel))]; ok {
		return v
	}
	return strings.ReplaceAll(rel, "_", " ")
}
