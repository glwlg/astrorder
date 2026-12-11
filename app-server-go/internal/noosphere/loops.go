package noosphere

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/decision"
	"astrorder.dev/app-server/internal/llmcompat"
	"astrorder.dev/app-server/internal/meetings"
	"astrorder.dev/app-server/internal/settingsapi"
)

type loopDismissalMap map[string]string   // loopID -> closedAt RFC3339
type loopDispositionMap map[string]string // loopID -> delegated | active

func (r *Repository) loadLoopDismissals(ctx context.Context) loopDismissalMap {
	out := loopDismissalMap{}
	if r.store == nil {
		return out
	}
	var saved loopDismissalMap
	if ok, err := r.readJSON(ctx, PrefLoopDismissals, &saved); err == nil && ok && saved != nil {
		return saved
	}
	return out
}

func (r *Repository) saveLoopDismissals(ctx context.Context, m loopDismissalMap) error {
	if r.store == nil {
		return nil
	}
	return r.writeJSON(ctx, PrefLoopDismissals, m)
}

func (r *Repository) loadLoopDispositions(ctx context.Context) loopDispositionMap {
	out := loopDispositionMap{}
	if r.store == nil {
		return out
	}
	var saved loopDispositionMap
	if ok, err := r.readJSON(ctx, PrefLoopDispositions, &saved); err == nil && ok && saved != nil {
		return saved
	}
	return out
}

func (r *Repository) saveLoopDispositions(ctx context.Context, m loopDispositionMap) error {
	if r.store == nil {
		return nil
	}
	return r.writeJSON(ctx, PrefLoopDispositions, m)
}

func isDelegatedLoop(lp OpenLoop, rels []Relation, selfID string, dispositions loopDispositionMap) bool {
	if mode, ok := dispositions[lp.ID]; ok {
		if mode == "delegated" {
			return true
		}
		if mode == "active" {
			return false
		}
	}
	text := strings.ToLower(lp.Title + " " + lp.Context)
	for _, kw := range []string{"放手", "轻过问", "节点过问", "节点知情", "不搞带教", "不催办", "低频过问", "低频关注", "委派托管"} {
		if strings.Contains(text, kw) {
			return true
		}
	}
	if lp.EntityID != "" && selfID != "" {
		for _, rel := range rels {
			if (rel.FromID == selfID && rel.ToID == lp.EntityID) || (rel.ToID == selfID && rel.FromID == lp.EntityID) {
				rl := strings.ToLower(rel.Rel + " " + rel.Label + " " + rel.Note)
				if strings.Contains(rl, "放手") || strings.Contains(rl, "轻过问") || strings.Contains(rl, "节点过问") || strings.Contains(rl, "delegated") {
					return true
				}
			}
		}
	}
	return false
}

// ComputeOpenLoops scans live meetings, personal todos, commitment memories, and stalled high-importance
// entities to build the Commitment & Stalled Loop Radar plus Constellation gravity alert overlays.
func (r *Repository) ComputeOpenLoops(ctx context.Context, realmRef string) (OpenLoopsResponse, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return OpenLoopsResponse{}, err
	}
	realmID := r.ResolveRealmID(ctx, realmRef)
	realms, _ := r.ListRealms(ctx)
	var activeRealm Realm
	for _, rm := range realms {
		if rm.ID == realmID {
			activeRealm = rm
			break
		}
	}

	identity, _ := r.GetIdentity(ctx)
	entities, _ := r.ListEntities(ctx, realmID)
	relations, _ := r.ListRelations(ctx, realmID)
	memories, _ := r.ListMemories(ctx, realmID, 250)
	dismissals := r.loadLoopDismissals(ctx)
	dispositions := r.loadLoopDispositions(ctx)
	now := r.now()

	selfTokens := buildSelfTokens(identity, entities)
	selfID := ""
	peopleEntities := make([]Entity, 0, len(entities))
	for _, e := range entities {
		if e.IsSelf && selfID == "" {
			selfID = e.ID
		}
		if strings.EqualFold(e.Kind, "person") && !e.IsSelf {
			peopleEntities = append(peopleEntities, e)
		}
	}

	owed := make([]OpenLoop, 0, 12)
	mine := make([]OpenLoop, 0, 12)
	stalled := make([]OpenLoop, 0, 12)
	delegated := make([]OpenLoop, 0, 8)
	seenLoopIDs := map[string]bool{}

	addLoop := func(lp OpenLoop) {
		if lp.ID == "" || seenLoopIDs[lp.ID] {
			return
		}
		if _, closed := dismissals[lp.ID]; closed {
			return
		}
		seenLoopIDs[lp.ID] = true
		if isDelegatedLoop(lp, relations, selfID, dispositions) {
			lp.Category = "delegated_loops"
			lp.TrackingMode = "delegated"
			lp.Severity = "low"
			if lp.StatusLabel == "" || lp.StatusLabel == "跟进中" || strings.HasPrefix(lp.StatusLabel, "停滞") {
				lp.StatusLabel = "委派 · 节点知情"
			}
			delegated = append(delegated, lp)
			return
		}
		lp.TrackingMode = "active"
		switch lp.Category {
		case "owed_to_me":
			owed = append(owed, lp)
		case "my_commitments":
			mine = append(mine, lp)
		default:
			stalled = append(stalled, lp)
		}
	}

	includeWorkStreams := realmID == "" || realmID == "realm_work" || activeRealm.ID == "realm_work"

	// 1. Open Meeting Action Items (only tracked items from completed meetings)
	if r.store != nil && includeWorkStreams {
		if mItems, _, err := meetings.ListActionItems(ctx, r.store, "open"); err == nil {
			for _, it := range mItems {
				if (it.TrackInInbox != nil && !*it.TrackInInbox) || strings.EqualFold(strings.TrimSpace(it.Ownership), "others") {
					continue
				}
				if activeRealm.ID != "" && strings.TrimSpace(it.ProjectKey) != "" &&
					!r.projectBelongsToRealm(ctx, it.ProjectKey, activeRealm, activeRealm.ID == "realm_work") {
					continue
				}
				owner := strings.TrimSpace(it.Owner)
				matchedEnt := findBestEntityForLoop(owner+" "+it.Text+" "+it.MeetingTitle, entities)
				if owner == "" {
					if p := findMentionedPerson(it.Text, peopleEntities); p != nil {
						owner = p.Name
						if matchedEnt == nil {
							matchedEnt = p
						}
					}
				}
				category := "my_commitments"
				switch strings.ToLower(strings.TrimSpace(it.Ownership)) {
				case "mine":
					category = "my_commitments"
				case "owed_to_me":
					category = "owed_to_me"
				default:
					if owner != "" && !isOwnerSelf(owner, selfTokens) {
						category = "owed_to_me"
					}
				}
				overdueDays, hasDue := computeDueDeltaDays(it.DueDate, now)
				severity, statusLabel := classifyLoopUrgency(overdueDays, hasDue, it.Priority)
				lp := OpenLoop{
					ID:           "meeting:" + it.MeetingID + ":" + it.ID,
					RealmID:      fallbackRealmID(realmID),
					Category:     category,
					Title:        trimRunes(strings.TrimSpace(it.Text), 72),
					Counterparty: owner,
					DueDate:      strings.TrimSpace(it.DueDate),
					OverdueDays:  overdueDays,
					StatusLabel:  statusLabel,
					Severity:     severity,
					Source:       "meeting",
					SourceID:     it.ID,
					MeetingID:    it.MeetingID,
					MeetingTitle: strings.TrimSpace(it.MeetingTitle),
					ProjectKey:   strings.TrimSpace(it.ProjectKey),
					Context:      strings.TrimSpace(it.Note),
					CreatedAt:    it.CreatedAt,
				}
				if matchedEnt != nil {
					lp.EntityID = matchedEnt.ID
					lp.EntityName = matchedEnt.Name
				}
				addLoop(lp)
			}
		}

		// 2. Open Personal Todos
		if todos, _, err := settingsapi.ListTodos(ctx, r.store); err == nil {
			for _, it := range todos {
				if strings.EqualFold(strings.TrimSpace(it.Status), "done") {
					continue
				}
				if activeRealm.ID != "" && strings.TrimSpace(it.ProjectKey) != "" &&
					!r.projectBelongsToRealm(ctx, it.ProjectKey, activeRealm, activeRealm.ID == "realm_work") {
					continue
				}
				owner := strings.TrimSpace(it.Owner)
				matchedEnt := findBestEntityForLoop(owner+" "+it.Text+" "+it.Note, entities)
				if owner == "" {
					if p := findMentionedPerson(it.Text+" "+it.Note, peopleEntities); p != nil {
						owner = p.Name
						if matchedEnt == nil {
							matchedEnt = p
						}
					}
				}
				category := "my_commitments"
				if owner != "" && !isOwnerSelf(owner, selfTokens) {
					category = "owed_to_me"
				}
				overdueDays, hasDue := computeDueDeltaDays(it.DueDate, now)
				severity, statusLabel := classifyLoopUrgency(overdueDays, hasDue, it.Priority)
				lp := OpenLoop{
					ID:           "todo:" + it.ID,
					RealmID:      fallbackRealmID(realmID),
					Category:     category,
					Title:        trimRunes(strings.TrimSpace(it.Text), 72),
					Counterparty: owner,
					DueDate:      strings.TrimSpace(it.DueDate),
					OverdueDays:  overdueDays,
					StatusLabel:  statusLabel,
					Severity:     severity,
					Source:       "personal_todo",
					SourceID:     it.ID,
					ProjectKey:   strings.TrimSpace(it.ProjectKey),
					Context:      strings.TrimSpace(it.Note),
					CreatedAt:    it.CreatedAt,
				}
				if matchedEnt != nil {
					lp.EntityID = matchedEnt.ID
					lp.EntityName = matchedEnt.Name
				}
				addLoop(lp)
			}
		}
	}

	// 3. Commitment Memories in Noosphere Chronicle
	entityByID := make(map[string]Entity, len(entities))
	for _, e := range entities {
		entityByID[e.ID] = e
	}
	for _, m := range memories {
		if !strings.EqualFold(m.Kind, "commitment") || isSupersededMemory(m) {
			continue
		}
		ageDays := 0
		if ts, ok := parseAnyTimestamp(m.OccurredAt); ok {
			ageDays = int(now.Sub(ts).Hours() / 24)
		} else if ts, ok := parseAnyTimestamp(m.CreatedAt); ok {
			ageDays = int(now.Sub(ts).Hours() / 24)
		}
		if ageDays < 0 {
			ageDays = 0
		}
		counterparty := ""
		var matchedEnt *Entity
		for _, eid := range m.EntityIDs {
			if e, ok := entityByID[eid]; ok {
				if matchedEnt == nil {
					cp := e
					matchedEnt = &cp
				}
				if strings.EqualFold(e.Kind, "person") && !e.IsSelf && counterparty == "" {
					counterparty = e.Name
				}
			}
		}
		if counterparty == "" {
			if p := findMentionedPerson(m.Title+" "+m.Content, peopleEntities); p != nil {
				counterparty = p.Name
				if matchedEnt == nil {
					matchedEnt = p
				}
			}
		}
		category := "my_commitments"
		if counterparty != "" && !isOwnerSelf(counterparty, selfTokens) {
			category = "owed_to_me"
		}
		severity := "medium"
		statusLabel := "跟进中"
		if ageDays >= 7 {
			severity = "high"
			statusLabel = fmt.Sprintf("已承诺 %d 天", ageDays)
		} else if ageDays >= 3 {
			statusLabel = fmt.Sprintf("跟进 %d 天", ageDays)
		}
		lp := OpenLoop{
			ID:           "memory:" + m.ID,
			RealmID:      m.RealmID,
			Category:     category,
			Title:        trimRunes(m.Title, 72),
			Counterparty: counterparty,
			StalledDays:  ageDays,
			StatusLabel:  statusLabel,
			Severity:     severity,
			Source:       "memory",
			SourceID:     m.ID,
			Context:      trimRunes(m.Content, 140),
			CreatedAt:    m.OccurredAt,
		}
		if matchedEnt != nil {
			lp.EntityID = matchedEnt.ID
			lp.EntityName = matchedEnt.Name
		}
		addLoop(lp)
	}

	// 4. Stalled / Blocked High-Importance Entities
	latestTouchByEntity := map[string]time.Time{}
	for _, m := range memories {
		ts, ok := parseAnyTimestamp(m.OccurredAt)
		if !ok {
			ts, ok = parseAnyTimestamp(m.CreatedAt)
		}
		if !ok {
			continue
		}
		for _, eid := range m.EntityIDs {
			if prev, exists := latestTouchByEntity[eid]; !exists || ts.After(prev) {
				latestTouchByEntity[eid] = ts
			}
		}
	}
	for _, e := range entities {
		if e.IsSelf || strings.EqualFold(e.Status, "done") || strings.EqualFold(e.Status, "archived") {
			continue
		}
		isBlocked := strings.EqualFold(e.Status, "blocked")
		isWatchHigh := strings.EqualFold(e.Status, "watch") && e.Importance >= 4
		lastTouch, hasTouch := latestTouchByEntity[e.ID]
		if ts, ok := parseAnyTimestamp(e.LastActiveAt); ok && (!hasTouch || ts.After(lastTouch)) {
			lastTouch = ts
			hasTouch = true
		}
		if !hasTouch {
			if ts, ok := parseAnyTimestamp(e.UpdatedAt); ok {
				lastTouch = ts
				hasTouch = true
			}
		}
		stalledDays := 0
		if hasTouch {
			stalledDays = int(now.Sub(lastTouch).Hours() / 24)
			if stalledDays < 0 {
				stalledDays = 0
			}
		}
		isStalledProject := e.Importance >= 4 && (e.Kind == "project" || e.Kind == "system" || e.Kind == "goal") && stalledDays >= 7
		if !isBlocked && !isWatchHigh && !isStalledProject {
			continue
		}
		severity := "medium"
		statusLabel := fmt.Sprintf("停滞 %d 天", maxInt(stalledDays, 1))
		if isBlocked {
			severity = "high"
			if stalledDays > 0 {
				statusLabel = fmt.Sprintf("卡点阻塞 · %d 天", stalledDays)
			} else {
				statusLabel = "卡点阻塞"
			}
		} else if stalledDays >= 14 {
			severity = "high"
		} else if isWatchHigh && stalledDays < 7 {
			statusLabel = "重点盯防"
		}
		addLoop(OpenLoop{
			ID:          "entity:" + e.ID,
			RealmID:     e.RealmID,
			Category:    "stalled_loops",
			Title:       e.Name,
			StalledDays: stalledDays,
			StatusLabel: statusLabel,
			Severity:    severity,
			Source:      "entity",
			SourceID:    e.ID,
			EntityID:    e.ID,
			EntityName:  e.Name,
			ProjectKey:  e.LinkedProject,
			Context:     trimRunes(e.Summary, 140),
			CreatedAt:   e.UpdatedAt,
		})
	}

	owed, mine, delegated = r.refineOpenLoopsWithDecisionModel(ctx, &activeRealm, identity, owed, mine, delegated, memories, dispositions)

	sortOpenLoops(owed)
	sortOpenLoops(mine)
	sortOpenLoops(stalled)
	sortOpenLoops(delegated)

	// Build EntityGravityAlert map for Orrery Constellation overlay
	entityAlerts := map[string]EntityGravityAlert{}
	registerAlert := func(lp OpenLoop) {
		if lp.EntityID == "" {
			return
		}
		sev := "stalled"
		if lp.OverdueDays > 0 || lp.Severity == "high" && lp.Category != "stalled_loops" {
			sev = "overdue"
		} else if lp.DueDate != "" && lp.OverdueDays >= -2 {
			sev = "due_soon"
		}
		rank := map[string]int{"overdue": 3, "due_soon": 2, "stalled": 1}
		if existing, ok := entityAlerts[lp.EntityID]; ok && rank[existing.Severity] >= rank[sev] {
			return
		}
		badge := lp.StatusLabel
		if lp.Title != "" && lp.Title != lp.EntityName {
			badge = lp.StatusLabel + " · " + trimRunes(lp.Title, 14)
		}
		entityAlerts[lp.EntityID] = EntityGravityAlert{
			EntityID:    lp.EntityID,
			EntityName:  lp.EntityName,
			Severity:    sev,
			BadgeText:   badge,
			LoopID:      lp.ID,
			OverdueDays: lp.OverdueDays,
		}
	}
	for _, lp := range owed {
		registerAlert(lp)
	}
	for _, lp := range mine {
		registerAlert(lp)
	}
	for _, lp := range stalled {
		registerAlert(lp)
	}

	return OpenLoopsResponse{
		OK:             true,
		RealmID:        realmID,
		OwedToMe:       owed,
		MyCommitments:  mine,
		StalledLoops:   stalled,
		DelegatedLoops: delegated,
		Counts: map[string]int{
			"owed_to_me":      len(owed),
			"my_commitments":  len(mine),
			"stalled_loops":   len(stalled),
			"delegated_loops": len(delegated),
			"total":           len(owed) + len(mine) + len(stalled),
		},
		EntityAlerts: entityAlerts,
		GeneratedAt:  r.nowRFC3339(),
	}, nil
}

// refineOpenLoopsWithDecisionModel uses one cached batched Decision Model call to disambiguate
// loop ownership (owed_to_me vs my_commitments vs delegated) and filter out loops clearly proven
// closed/completed by recent Chronicle memories. Explicit manual user dispositions always take precedence.
func (r *Repository) refineOpenLoopsWithDecisionModel(
	ctx context.Context,
	activeRealm *Realm,
	identity Identity,
	owed, mine, delegated []OpenLoop,
	memories []Memory,
	dispositions loopDispositionMap,
) ([]OpenLoop, []OpenLoop, []OpenLoop) {
	if r.store == nil || (len(owed) == 0 && len(mine) == 0) {
		return owed, mine, delegated
	}
	candidates := make([]OpenLoop, 0, len(owed)+len(mine))
	for _, lp := range owed {
		if _, explicit := dispositions[lp.ID]; !explicit {
			candidates = append(candidates, lp)
		}
	}
	for _, lp := range mine {
		if _, explicit := dispositions[lp.ID]; !explicit {
			candidates = append(candidates, lp)
		}
	}
	if len(candidates) == 0 {
		return owed, mine, delegated
	}
	const maxBatch = 12
	if len(candidates) > maxBatch {
		candidates = candidates[:maxBatch]
	}

	recentMemItems := make([]map[string]any, 0, minInt(len(memories), 10))
	var cacheSig strings.Builder
	cacheSig.WriteString(fallbackOwnerName(identity))
	for i, m := range memories {
		if i >= 10 || isSupersededMemory(m) {
			break
		}
		recentMemItems = append(recentMemItems, map[string]any{
			"title":       m.Title,
			"content":     trimRunes(m.Content, 120),
			"occurred_at": m.OccurredAt,
		})
		cacheSig.WriteString("|m:")
		cacheSig.WriteString(m.ID)
	}

	loopItems := make([]map[string]any, 0, len(candidates))
	questions := make(map[string]any, len(candidates))
	for i, lp := range candidates {
		loopItems = append(loopItems, map[string]any{
			"index":            i,
			"title":            lp.Title,
			"counterparty":     lp.Counterparty,
			"context":          trimRunes(lp.Context, 120),
			"current_category": lp.Category,
			"due_date":         lp.DueDate,
		})
		cacheSig.WriteString("|l:")
		cacheSig.WriteString(lp.ID)
		cacheSig.WriteString(":")
		cacheSig.WriteString(lp.Title)

		questions[fmt.Sprintf("loop_%d", i)] = map[string]any{
			"type": "choice",
			"instructions": fmt.Sprintf(
				"Classify open loop index %d (%q) for owner %q using state.loops[%d], state.owner_bio, and state.recent_memories. "+
					"Choose 'already_closed' ONLY if state.recent_memories explicitly proves this specific item has already been completed, delivered, or canceled. "+
					"Choose 'not_my_business' if this is clearly a third-party task between other meeting participants that does NOT require %q to execute or chase. "+
					"Choose 'delegated' if the loop text/context clearly indicates it was handed off to someone else with low-touch oversight only.",
				i, lp.Title, fallbackOwnerName(identity), i, fallbackOwnerName(identity),
			),
			"criteria": map[string]string{
				"owed_to_me":      "Waiting on another person/team to deliver, confirm, or reply directly to the owner.",
				"my_commitments":  "The owner personally owes this action, follow-up, or deliverable.",
				"delegated":       "Delegated/handed off to someone else; owner only needs occasional milestone awareness.",
				"not_my_business": "Third-party task between other attendees or unrelated meeting note that does not require the owner to execute or track.",
				"already_closed":  "Explicitly proven completed, delivered, or canceled in state.recent_memories.",
			},
		}
	}

	requireSafe := RealmRequiresSensitivityGuard(ctx, r.store, activeRealm, "")
	evalRes, err := decision.Evaluate(ctx, r.store, decision.EvalRequest{
		Feature: "noosphere.loops",
		State: map[string]any{
			"owner":           fallbackOwnerName(identity),
			"owner_tagline":   strings.TrimSpace(identity.Tagline),
			"owner_bio":       trimRunes(strings.TrimSpace(identity.Bio), 240),
			"loops":           loopItems,
			"recent_memories": recentMemItems,
		},
		Questions:          questions,
		CacheKey:           "loops:" + shortHash(cacheSig.String()),
		CacheTTL:           5 * time.Minute,
		Timeout:            9 * time.Second,
		RequireSafeChannel: requireSafe,
		HTTPClient:         r.getHTTPClient(),
	})
	if err != nil {
		return owed, mine, delegated
	}

	reclassified := make(map[string]string, len(candidates))
	for i, lp := range candidates {
		ans := evalRes.Choice(fmt.Sprintf("loop_%d", i))
		switch ans.Choice {
		case "already_closed":
			if !ans.HasConfidence || ans.Confidence >= 0.82 {
				reclassified[lp.ID] = "already_closed"
			}
		case "owed_to_me", "my_commitments", "delegated", "not_my_business":
			if !ans.HasConfidence || ans.Confidence >= 0.76 {
				reclassified[lp.ID] = ans.Choice
			}
		}
	}
	if len(reclassified) == 0 {
		return owed, mine, delegated
	}

	nextOwed := make([]OpenLoop, 0, len(owed))
	nextMine := make([]OpenLoop, 0, len(mine))
	nextDelegated := append([]OpenLoop(nil), delegated...)
	route := func(lp OpenLoop) {
		target, changed := reclassified[lp.ID]
		if !changed {
			if lp.Category == "owed_to_me" {
				nextOwed = append(nextOwed, lp)
			} else {
				nextMine = append(nextMine, lp)
			}
			return
		}
		switch target {
		case "already_closed", "not_my_business":
			return
		case "delegated":
			lp.Category = "delegated_loops"
			lp.TrackingMode = "delegated"
			lp.Severity = "low"
			if lp.StatusLabel == "" || lp.StatusLabel == "跟进中" {
				lp.StatusLabel = "委派 · 节点知情"
			}
			nextDelegated = append(nextDelegated, lp)
		case "owed_to_me":
			lp.Category = "owed_to_me"
			nextOwed = append(nextOwed, lp)
		case "my_commitments":
			lp.Category = "my_commitments"
			nextMine = append(nextMine, lp)
		}
	}
	for _, lp := range owed {
		route(lp)
	}
	for _, lp := range mine {
		route(lp)
	}
	return nextOwed, nextMine, nextDelegated
}

// ResolveOpenLoop either closes an open loop (syncing back to todo/meeting when applicable)
// or drafts a concise owner-style follow-up nudge.
func (r *Repository) ResolveOpenLoop(ctx context.Context, httpClient *http.Client, req ResolveOpenLoopRequest) (ResolveOpenLoopResponse, error) {
	loopID := strings.TrimSpace(req.LoopID)
	if loopID == "" {
		return ResolveOpenLoopResponse{}, fmt.Errorf("%w: loop_id is required", ErrInvalidInput)
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "" {
		action = "close"
	}

	loopsResp, err := r.ComputeOpenLoops(ctx, req.RealmID)
	if err != nil {
		return ResolveOpenLoopResponse{}, err
	}
	var target *OpenLoop
	all := make([]OpenLoop, 0, len(loopsResp.OwedToMe)+len(loopsResp.MyCommitments)+len(loopsResp.StalledLoops)+len(loopsResp.DelegatedLoops))
	all = append(all, loopsResp.OwedToMe...)
	all = append(all, loopsResp.MyCommitments...)
	all = append(all, loopsResp.StalledLoops...)
	all = append(all, loopsResp.DelegatedLoops...)
	for i := range all {
		if all[i].ID == loopID {
			cp := all[i]
			target = &cp
			break
		}
	}

	switch action {
	case "delegate":
		dispositions := r.loadLoopDispositions(ctx)
		dispositions[loopID] = "delegated"
		if err := r.saveLoopDispositions(ctx, dispositions); err != nil {
			return ResolveOpenLoopResponse{}, err
		}
		dismissals := r.loadLoopDismissals(ctx)
		if _, wasDismissed := dismissals[loopID]; wasDismissed {
			delete(dismissals, loopID)
			_ = r.saveLoopDismissals(ctx, dismissals)
		}
		return ResolveOpenLoopResponse{
			OK:      true,
			LoopID:  loopID,
			Action:  action,
			Closed:  true,
			Loop:    target,
			Message: "已切换为「委派 · 节点知情」，不再列入催办提醒",
		}, nil

	case "restore":
		dispositions := r.loadLoopDispositions(ctx)
		dispositions[loopID] = "active"
		_ = r.saveLoopDispositions(ctx, dispositions)
		dismissals := r.loadLoopDismissals(ctx)
		if _, wasDismissed := dismissals[loopID]; wasDismissed {
			delete(dismissals, loopID)
			_ = r.saveLoopDismissals(ctx, dismissals)
		}
		return ResolveOpenLoopResponse{
			OK:      true,
			LoopID:  loopID,
			Action:  action,
			Closed:  false,
			Loop:    target,
			Message: "已恢复为主动跟进追踪",
		}, nil

	case "close", "snooze":
		dismissals := r.loadLoopDismissals(ctx)
		dismissals[loopID] = r.nowRFC3339()
		if err := r.saveLoopDismissals(ctx, dismissals); err != nil {
			return ResolveOpenLoopResponse{}, err
		}
		if action == "close" && r.store != nil {
			done := "done"
			if strings.HasPrefix(loopID, "todo:") {
				todoID := strings.TrimPrefix(loopID, "todo:")
				_, _ = settingsapi.UpdateTodo(ctx, r.store, todoID, settingsapi.OfficeTodoPatch{Status: &done})
			} else if strings.HasPrefix(loopID, "meeting:") {
				rest := strings.TrimPrefix(loopID, "meeting:")
				if idx := strings.LastIndex(rest, ":"); idx > 0 {
					meetingID := rest[:idx]
					itemID := rest[idx+1:]
					_, _, _ = meetings.PatchActionItem(ctx, r.store, meetings.ActionItemPatchRequest{
						MeetingID: meetingID,
						ItemID:    itemID,
						Status:    &done,
					})
				}
			}
		}
		return ResolveOpenLoopResponse{
			OK:      true,
			LoopID:  loopID,
			Action:  action,
			Closed:  true,
			Loop:    target,
			Message: "已标记闭环",
		}, nil

	case "draft_nudge":
		if target == nil {
			return ResolveOpenLoopResponse{}, fmt.Errorf("%w: 未找到该承诺项", ErrNotFound)
		}
		identity, _ := r.GetIdentity(ctx)
		draft := buildLocalNudgeDraft(identity, *target)
		// Optionally refine via safe helper LLM if channel is safe for sensitive realm
		realmID := target.RealmID
		if realmID == "" {
			realmID = "realm_work"
		}
		var rm *Realm
		if realms, rErr := r.ListRealms(ctx); rErr == nil {
			for i := range realms {
				if realms[i].ID == realmID {
					rm = &realms[i]
					break
				}
			}
		}
		llmCfg, _, llmBlocked := ResolveSafeHelperLLM(ctx, r.store, rm, target.Title, "", "", false)
		if isHelperModelCallable(llmCfg) && !llmBlocked {
			client := httpClient
			if client == nil {
				client = r.getHTTPClient()
			}
			if client == nil {
				client = &http.Client{Timeout: 25 * time.Second}
			}
			sys := fmt.Sprintf("你是%s的沟通助理。请用克制、专业、直接、不啰嗦的语气（风格：%s），起草一条 2 句话以内的微信/钉钉催办消息，只输出可直接复制发送的正文，不要寒暄废话。",
				fallbackOwnerName(identity), fallbackString(identity.VoiceStyle, "简洁务实、直奔结论"))
			usr := fmt.Sprintf("对象：%s\n事项：%s\n当前状态：%s\n补充背景：%s",
				fallbackString(target.Counterparty, "相关负责人"), target.Title, target.StatusLabel, target.Context)
			callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			res, callErr := llmcompat.CompleteChat(callCtx, client, llmCfg.ToChatRequest(240, []llmcompat.ChatMessage{
				{Role: "system", Content: sys},
				{Role: "user", Content: usr},
			}))
			cancel()
			if callErr == nil && res.Status < 400 && strings.TrimSpace(res.Content) != "" {
				draft = strings.TrimSpace(res.Content)
			}
		}
		target.DraftNudge = draft
		return ResolveOpenLoopResponse{
			OK:         true,
			LoopID:     loopID,
			Action:     action,
			DraftNudge: draft,
			Loop:       target,
			Message:    "催办草稿已生成",
		}, nil

	default:
		return ResolveOpenLoopResponse{}, fmt.Errorf("%w: unsupported action %q", ErrInvalidInput, action)
	}
}

func buildLocalNudgeDraft(id Identity, lp OpenLoop) string {
	who := strings.TrimSpace(lp.Counterparty)
	if who == "" {
		who = "这边"
	}
	topic := trimRunes(lp.Title, 42)
	if lp.OverdueDays > 0 {
		return fmt.Sprintf("%s你好，同步确认下「%s」目前进展（原节点已超出 %d 天），今天下班前方便给个明确时间点和交付口径吗？", who, topic, lp.OverdueDays)
	}
	if lp.DueDate != "" {
		return fmt.Sprintf("%s你好，提前对齐下「%s」（目标节点 %s），目前推进是否正常，有无需要我这边协调拍板的卡点？", who, topic, lp.DueDate)
	}
	return fmt.Sprintf("%s你好，跟进下「%s」的最新进展，麻烦同步下当前状态和下一步明确节点。", who, topic)
}

func buildSelfTokens(id Identity, entities []Entity) []string {
	tokens := []string{"我", "本人", "自己", "me", "self"}
	if strings.TrimSpace(id.OwnerName) != "" {
		tokens = append(tokens, strings.TrimSpace(id.OwnerName))
	}
	for _, e := range entities {
		if e.IsSelf {
			tokens = append(tokens, e.Name)
			tokens = append(tokens, e.Aliases...)
		}
	}
	return cleanStrings(tokens)
}

func isOwnerSelf(owner string, selfTokens []string) bool {
	lower := strings.ToLower(strings.TrimSpace(owner))
	if lower == "" {
		return true
	}
	for _, tok := range selfTokens {
		tl := strings.ToLower(strings.TrimSpace(tok))
		if tl != "" && (lower == tl || strings.Contains(lower, tl)) {
			return true
		}
	}
	return false
}

func findMentionedPerson(text string, people []Entity) *Entity {
	lower := strings.ToLower(text)
	for i := range people {
		p := &people[i]
		if len([]rune(p.Name)) >= 2 && strings.Contains(lower, strings.ToLower(p.Name)) {
			cp := *p
			return &cp
		}
		for _, alias := range p.Aliases {
			if len([]rune(alias)) >= 2 && strings.Contains(lower, strings.ToLower(alias)) {
				cp := *p
				return &cp
			}
		}
	}
	return nil
}

func findBestEntityForLoop(text string, entities []Entity) *Entity {
	lower := strings.ToLower(text)
	var best *Entity
	bestScore := 0
	for i := range entities {
		e := &entities[i]
		if e.IsSelf {
			continue
		}
		score := 0
		if len([]rune(e.Name)) >= 2 && strings.Contains(lower, strings.ToLower(e.Name)) {
			score += 10 + e.Importance
			if e.Kind == "person" {
				score += 4
			}
		}
		for _, alias := range e.Aliases {
			if len([]rune(alias)) >= 2 && strings.Contains(lower, strings.ToLower(alias)) {
				score += 7 + e.Importance
			}
		}
		if score > bestScore {
			bestScore = score
			cp := *e
			best = &cp
		}
	}
	return best
}

func computeDueDeltaDays(raw string, now time.Time) (int, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, false
	}
	layouts := []string{
		time.RFC3339,
		"2006-01-02",
		"2006/01/02",
		"2006-01-02 15:04",
		"2006-1-2",
	}
	for _, layout := range layouts {
		if t, err := time.ParseInLocation(layout, trimmed, now.Location()); err == nil {
			today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
			due := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, now.Location())
			return int(today.Sub(due).Hours() / 24), true
		}
	}
	return 0, false
}

func classifyLoopUrgency(overdueDays int, hasDue bool, priority string) (string, string) {
	if hasDue {
		switch {
		case overdueDays > 0:
			return "high", fmt.Sprintf("逾期 %d 天", overdueDays)
		case overdueDays == 0:
			return "high", "今日到期"
		case overdueDays == -1:
			return "medium", "明日到期"
		case overdueDays >= -3:
			return "medium", fmt.Sprintf("%d 天后到期", -overdueDays)
		default:
			return "low", fmt.Sprintf("%d 天后到期", -overdueDays)
		}
	}
	if strings.EqualFold(priority, "high") {
		return "high", "高优待闭环"
	}
	return "medium", "待推进"
}

func sortOpenLoops(items []OpenLoop) {
	sevRank := map[string]int{"high": 0, "medium": 1, "low": 2}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].OverdueDays != items[j].OverdueDays {
			return items[i].OverdueDays > items[j].OverdueDays
		}
		if sevRank[items[i].Severity] != sevRank[items[j].Severity] {
			return sevRank[items[i].Severity] < sevRank[items[j].Severity]
		}
		if items[i].StalledDays != items[j].StalledDays {
			return items[i].StalledDays > items[j].StalledDays
		}
		return items[i].Title < items[j].Title
	})
}

func fallbackRealmID(realmID string) string {
	if strings.TrimSpace(realmID) == "" {
		return "realm_work"
	}
	return realmID
}

func fallbackOwnerName(id Identity) string {
	if strings.TrimSpace(id.OwnerName) != "" {
		return strings.TrimSpace(id.OwnerName)
	}
	return "本尊"
}

func fallbackString(val, fallback string) string {
	if strings.TrimSpace(val) != "" {
		return strings.TrimSpace(val)
	}
	return fallback
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
