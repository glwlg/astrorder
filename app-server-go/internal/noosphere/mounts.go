package noosphere

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

const (
	PrefToolMounts           = "noosphere:tool_mounts"
	PrefToolMountsMigratedV1 = "noosphere:tool_mounts_migrated_v1"
)

// ToolMount binds a specific ToolConnector resource (and optional business subtype) to a Noosphere Realm,
// configuring reasoning tier, flagship escalation, guarded autonomy, IM notifications, and playbook hints.
type ToolMount struct {
	ID                 string                    `json:"id"`
	RealmID            string                    `json:"realm_id"`
	ConnectorID        string                    `json:"connector_id"`
	ConnectorName      string                    `json:"connector_name,omitempty"`
	ResourceID         string                    `json:"resource_id"`
	ResourceName       string                    `json:"resource_name,omitempty"`
	SubtypeID          string                    `json:"subtype_id,omitempty"`
	SubtypeName        string                    `json:"subtype_name,omitempty"`
	Enabled            bool                      `json:"enabled"`
	ReasoningTier      string                    `json:"reasoning_tier"`           // "fast" | "flagship", default "fast"
	EscalateToFlagship bool                      `json:"escalate_to_flagship"`     // default true when fast
	AutonomyMode       string                    `json:"autonomy_mode"`            // "manual" | "auto_high_confidence", default "manual"
	AutoMinConfidence  float64                   `json:"auto_min_confidence"`      // default 0.90, clamped 0.70..0.99
	NotifyIM           bool                      `json:"notify_im,omitempty"`
	IMChannel          string                    `json:"im_channel,omitempty"`
	PlaybookHint       string                    `json:"playbook_hint,omitempty"`
	Stats              *AgreementStats           `json:"stats,omitempty"`          // computed on read
	SubtypeStats       map[string]AgreementStats `json:"subtype_stats,omitempty"`  // computed on read
	CreatedAt          string                    `json:"created_at"`
	UpdatedAt          string                    `json:"updated_at"`
}

func (r *Repository) loadAllToolMountsUnlocked(ctx context.Context) []ToolMount {
	var all []ToolMount
	if r != nil && r.store != nil {
		_, _ = r.readJSON(ctx, PrefToolMounts, &all)
	}
	if all == nil {
		return []ToolMount{}
	}
	return all
}

func (r *Repository) saveAllToolMountsUnlocked(ctx context.Context, items []ToolMount) error {
	if r == nil || r.store == nil {
		return nil
	}
	clean := make([]ToolMount, len(items))
	for i, m := range items {
		m.Stats = nil
		m.SubtypeStats = nil
		clean[i] = m
	}
	return r.writeJSON(ctx, PrefToolMounts, clean)
}

func enrichMountWithStats(m ToolMount, cases []DecisionCase) ToolMount {
	overall := ComputeAgreementStats(cases, m.ID, m.SubtypeID)
	m.Stats = &overall

	// Compute per-subtype agreement stats when mount covers all subtypes (or has subtype cases)
	subtypes := map[string]bool{}
	for _, c := range cases {
		if c.MountID == m.ID && strings.TrimSpace(c.SubtypeID) != "" {
			subtypes[strings.TrimSpace(c.SubtypeID)] = true
		}
	}
	if len(subtypes) > 0 {
		m.SubtypeStats = make(map[string]AgreementStats, len(subtypes))
		for sid := range subtypes {
			m.SubtypeStats[sid] = ComputeAgreementStats(cases, m.ID, sid)
		}
	}
	return m
}

func (r *Repository) enrichMountNamesFromConnector(ctx context.Context, m *ToolMount) {
	if r == nil || m == nil || strings.TrimSpace(m.ConnectorID) == "" {
		return
	}
	conn, ok := r.GetConnector(m.ConnectorID)
	if !ok {
		return
	}
	info := conn.Info(ctx)
	if strings.TrimSpace(m.ConnectorName) == "" && strings.TrimSpace(info.Name) != "" {
		m.ConnectorName = strings.TrimSpace(info.Name)
	}
	for _, res := range info.Resources {
		resMatch := strings.EqualFold(strings.TrimSpace(res.ID), strings.TrimSpace(m.ResourceID)) ||
			(strings.TrimSpace(m.ResourceName) != "" && strings.EqualFold(strings.TrimSpace(res.Name), strings.TrimSpace(m.ResourceName)))
		if !resMatch {
			continue
		}
		if strings.TrimSpace(m.ResourceName) == "" {
			m.ResourceName = strings.TrimSpace(res.Name)
		}
		if strings.TrimSpace(m.SubtypeID) != "" && strings.TrimSpace(m.SubtypeName) == "" {
			for _, st := range res.Subtypes {
				if strings.EqualFold(strings.TrimSpace(st.ID), strings.TrimSpace(m.SubtypeID)) {
					m.SubtypeName = strings.TrimSpace(st.Name)
					break
				}
			}
		}
		break
	}
}

// ListToolMounts returns all ToolMounts optionally filtered by Realm, enriched with live AgreementStats.
func (r *Repository) ListToolMounts(ctx context.Context, realmRef string) ([]ToolMount, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return nil, err
	}
	realmID := r.ResolveRealmID(ctx, realmRef)

	r.mu.Lock()
	all := r.loadAllToolMountsUnlocked(ctx)
	cases := r.loadAllDecisionCases(ctx)
	r.mu.Unlock()

	out := make([]ToolMount, 0, len(all))
	for _, m := range all {
		if realmID != "" && m.RealmID != "" && m.RealmID != realmID {
			continue
		}
		out = append(out, enrichMountWithStats(m, cases))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Enabled != out[j].Enabled {
			return out[i].Enabled
		}
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out, nil
}

// GetToolMount fetches a single ToolMount by ID, enriched with live AgreementStats.
func (r *Repository) GetToolMount(ctx context.Context, id string) (ToolMount, bool) {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return ToolMount{}, false
	}
	r.mu.Lock()
	all := r.loadAllToolMountsUnlocked(ctx)
	cases := r.loadAllDecisionCases(ctx)
	r.mu.Unlock()
	for _, m := range all {
		if m.ID == cleanID {
			return enrichMountWithStats(m, cases), true
		}
	}
	return ToolMount{}, false
}

// UpsertToolMount creates or updates a ToolMount with validated defaults and marks migration complete.
func (r *Repository) UpsertToolMount(ctx context.Context, in ToolMount) (ToolMount, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return ToolMount{}, err
	}
	in.ConnectorID = strings.TrimSpace(in.ConnectorID)
	if in.ConnectorID == "" {
		return ToolMount{}, fmt.Errorf("%w: connector_id is required", ErrInvalidInput)
	}
	in.RealmID = r.ResolveRealmID(ctx, in.RealmID)
	if in.RealmID == "" {
		in.RealmID = "realm_work"
	}
	in.ConnectorName = strings.TrimSpace(in.ConnectorName)
	in.ResourceID = strings.TrimSpace(in.ResourceID)
	if in.ResourceID == "" {
		in.ResourceID = "*"
	}
	in.ResourceName = strings.TrimSpace(in.ResourceName)
	in.SubtypeID = strings.TrimSpace(in.SubtypeID)
	in.SubtypeName = strings.TrimSpace(in.SubtypeName)
	in.IMChannel = strings.TrimSpace(in.IMChannel)
	in.PlaybookHint = trimRunes(strings.TrimSpace(in.PlaybookHint), 600)

	rawTier := strings.ToLower(strings.TrimSpace(in.ReasoningTier))
	tierWasEmpty := rawTier == ""
	switch rawTier {
	case "flagship":
		in.ReasoningTier = "flagship"
	default:
		in.ReasoningTier = "fast"
	}

	switch strings.ToLower(strings.TrimSpace(in.AutonomyMode)) {
	case "auto_high_confidence":
		in.AutonomyMode = "auto_high_confidence"
	default:
		in.AutonomyMode = "manual"
	}
	if in.AutoMinConfidence <= 0 {
		in.AutoMinConfidence = 0.90
	} else {
		in.AutoMinConfidence = clampFloat(in.AutoMinConfidence, 0.70, 0.99)
	}

	// Enrich display names from registered connector outside the repo lock
	r.enrichMountNamesFromConnector(ctx, &in)

	r.mu.Lock()
	all := r.loadAllToolMountsUnlocked(ctx)
	now := r.nowRFC3339()

	idx := -1
	for i := range all {
		if in.ID != "" && all[i].ID == strings.TrimSpace(in.ID) {
			idx = i
			break
		}
		if in.ID == "" &&
			all[i].RealmID == in.RealmID &&
			strings.EqualFold(all[i].ConnectorID, in.ConnectorID) &&
			strings.EqualFold(all[i].ResourceID, in.ResourceID) &&
			strings.EqualFold(all[i].SubtypeID, in.SubtypeID) {
			idx = i
			break
		}
	}

	if idx >= 0 {
		existing := all[idx]
		in.ID = existing.ID
		if in.ConnectorName == "" {
			in.ConnectorName = existing.ConnectorName
		}
		if in.ResourceName == "" {
			in.ResourceName = existing.ResourceName
		}
		if in.SubtypeName == "" {
			in.SubtypeName = existing.SubtypeName
		}
		if tierWasEmpty {
			in.EscalateToFlagship = existing.EscalateToFlagship
		}
		in.CreatedAt = existing.CreatedAt
		in.UpdatedAt = now
		all[idx] = in
	} else {
		if in.ID == "" {
			in.ID = randomID("mnt")
		}
		if tierWasEmpty {
			in.EscalateToFlagship = true
		}
		in.CreatedAt = now
		in.UpdatedAt = now
		all = append(all, in)
	}

	if err := r.saveAllToolMountsUnlocked(ctx, all); err != nil {
		r.mu.Unlock()
		return ToolMount{}, err
	}
	// Mark migrated once the user explicitly configures mounts so deleted defaults aren't recreated.
	_ = r.writeJSON(ctx, PrefToolMountsMigratedV1, true)
	cases := r.loadAllDecisionCases(ctx)
	r.mu.Unlock()

	return enrichMountWithStats(in, cases), nil
}

// DeleteToolMount removes a ToolMount by ID.
func (r *Repository) DeleteToolMount(ctx context.Context, id string) error {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return fmt.Errorf("%w: id is required", ErrInvalidInput)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	all := r.loadAllToolMountsUnlocked(ctx)
	next := make([]ToolMount, 0, len(all))
	found := false
	for _, m := range all {
		if m.ID == cleanID {
			found = true
			continue
		}
		next = append(next, m)
	}
	if !found {
		return fmt.Errorf("%w: 未找到对应工具挂载配置", ErrNotFound)
	}
	if err := r.saveAllToolMountsUnlocked(ctx, next); err != nil {
		return err
	}
	_ = r.writeJSON(ctx, PrefToolMountsMigratedV1, true)
	return nil
}

// MatchToolMounts finds all enabled ToolMounts matching (connectorID, resourceID, resourceName, subtypeID).
// Matching rules:
//   - ConnectorID must match (case-insensitive)
//   - Resource matches exact resource_id, fallback resource_id == "*", or resource_name case-insensitive match
//   - Subtype matches subtype_id == "" / "*" or exact subtype_id match
// When multiple mounts match within the same Realm, the most specific mount for that Realm wins.
func (r *Repository) MatchToolMounts(ctx context.Context, connectorID, resourceID, resourceName, subtypeID string) []ToolMount {
	connID := strings.TrimSpace(connectorID)
	if connID == "" {
		return nil
	}
	resID := strings.TrimSpace(resourceID)
	resName := strings.TrimSpace(resourceName)
	subID := strings.TrimSpace(subtypeID)

	r.mu.Lock()
	all := r.loadAllToolMountsUnlocked(ctx)
	cases := r.loadAllDecisionCases(ctx)
	r.mu.Unlock()

	type scoredMount struct {
		mount ToolMount
		score int
	}
	byRealm := map[string]scoredMount{}
	realmOrder := make([]string, 0, 4)

	for _, m := range all {
		if !m.Enabled {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(m.ConnectorID), connID) {
			continue
		}

		// Resource match & specificity
		mResID := strings.TrimSpace(m.ResourceID)
		mResName := strings.TrimSpace(m.ResourceName)
		isWildcardRes := mResID == "*" || mResID == "" || strings.EqualFold(mResID, "all")
		resScore := 0
		switch {
		case !isWildcardRes && resID != "" && strings.EqualFold(mResID, resID):
			resScore = 4
		case !isWildcardRes && mResName != "" && resName != "" && strings.EqualFold(mResName, resName):
			resScore = 3
		case !isWildcardRes && resName != "" && strings.EqualFold(mResID, resName):
			resScore = 3
		case isWildcardRes:
			resScore = 1
		default:
			continue
		}

		// Subtype match & specificity
		mSubID := strings.TrimSpace(m.SubtypeID)
		subScore := 0
		switch {
		case mSubID != "" && mSubID != "*" && subID != "" && strings.EqualFold(mSubID, subID):
			subScore = 4
		case mSubID == "" || mSubID == "*":
			subScore = 1
		default:
			continue
		}

		totalScore := resScore*10 + subScore
		prev, exists := byRealm[m.RealmID]
		if !exists {
			realmOrder = append(realmOrder, m.RealmID)
			byRealm[m.RealmID] = scoredMount{mount: m, score: totalScore}
		} else if totalScore > prev.score {
			byRealm[m.RealmID] = scoredMount{mount: m, score: totalScore}
		}
	}

	out := make([]ToolMount, 0, len(realmOrder))
	for _, rid := range realmOrder {
		out = append(out, enrichMountWithStats(byRealm[rid].mount, cases))
	}
	return out
}

// EnsureDefaultMountsMigrated runs a one-time idempotent migration (guarded by PrefToolMountsMigratedV1)
// so existing users who previously relied on OA Web Sentinel rules or historical oa_sentinel packs
// automatically receive a clean manual ToolMount on realm_work without hardcoded sniffing in sensory.go.
func (r *Repository) EnsureDefaultMountsMigrated(ctx context.Context) ([]ToolMount, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return nil, err
	}

	r.mu.Lock()
	var migrated bool
	if ok, _ := r.readJSON(ctx, PrefToolMountsMigratedV1, &migrated); ok && migrated {
		r.mu.Unlock()
		return nil, nil
	}
	// Check if PrefToolMounts already exists (even if empty, meaning user initialized it)
	if r.store != nil {
		if pref, err := r.store.GetPreference(ctx, PrefToolMounts); err == nil && pref.Exists {
			_ = r.writeJSON(ctx, PrefToolMountsMigratedV1, true)
			r.mu.Unlock()
			return nil, nil
		}
	}
	historicalPacks := r.loadAllPreFlightPacks(ctx)
	r.mu.Unlock()

	var candidates []ToolMount
	if conn, ok := r.GetConnector("web_sentinel"); ok {
		info := conn.Info(ctx)
		for _, res := range info.Resources {
			hay := strings.ToLower(res.ID + " " + res.Name + " " + res.Description)
			if strings.Contains(hay, "oa") || strings.Contains(hay, "审批") || strings.Contains(hay, "待办") || strings.Contains(hay, "门户") {
				candidates = append(candidates, ToolMount{
					RealmID:            "realm_work",
					ConnectorID:        "web_sentinel",
					ConnectorName:      fallbackString(info.Name, "网页哨兵"),
					ResourceID:         fallbackString(res.ID, "*"),
					ResourceName:       res.Name,
					Enabled:            true,
					ReasoningTier:      "fast",
					EscalateToFlagship: true,
					AutonomyMode:       "manual",
					AutoMinConfidence:  0.90,
				})
			}
		}
	}

	if len(candidates) == 0 {
		hasHistoricalOA := false
		for _, p := range historicalPacks {
			if strings.EqualFold(strings.TrimSpace(p.Source), "oa_sentinel") {
				hasHistoricalOA = true
				break
			}
		}
		if hasHistoricalOA {
			candidates = append(candidates, ToolMount{
				RealmID:            "realm_work",
				ConnectorID:        "web_sentinel",
				ConnectorName:      "网页哨兵",
				ResourceID:         "*",
				ResourceName:       "全部监控规则",
				Enabled:            true,
				ReasoningTier:      "fast",
				EscalateToFlagship: true,
				AutonomyMode:       "manual",
				AutoMinConfidence:  0.90,
			})
		}
	}

	created := make([]ToolMount, 0, len(candidates))
	for _, cand := range candidates {
		saved, err := r.UpsertToolMount(ctx, cand)
		if err != nil {
			return created, err
		}
		created = append(created, saved)
	}

	r.mu.Lock()
	_ = r.writeJSON(ctx, PrefToolMountsMigratedV1, true)
	r.mu.Unlock()

	return created, nil
}
