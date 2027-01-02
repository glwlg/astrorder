package noosphere

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/meetings"
	"astrorder.dev/app-server/internal/settingsapi"
	"astrorder.dev/app-server/internal/store"
)

// The existing clock reads business projections, not arbitrary EventHub payloads.
// Each object has its own quiet period: a busy project cannot starve another one.
type selfSignal struct {
	selfFact
	Ref     string `json:"ref"`
	Version string `json:"version"`
	closed  bool
	kind    string
}

type signalState struct {
	Seen    string
	Pending string
	Since   int64
}

func validSenses(kinds []string) bool {
	if len(kinds) > 5 {
		return false
	}
	for i, k := range kinds {
		if slices.Contains(kinds[:i], k) {
			return false
		}
		switch k {
		case "projects", "todos", "meetings", "calendar", "tools":
		default:
			return false
		}
	}
	return true
}

func (s *selfSession) signal(ref string) *selfSignal {
	for i := range s.Signals {
		if s.Signals[i].Ref == ref {
			return &s.Signals[i]
		}
	}
	return nil
}

func (s *selfSession) observe(now int64, baseline bool) *selfSignal {
	a := &s.attention
	var next *selfSignal
	if len(a.Senses) == 0 {
		return nil
	}
	states := make(map[string]signalState, len(s.Signals))
	for i := range s.Signals {
		v := &s.Signals[i]
		st := a.Observed[v.Ref]
		switch {
		case baseline || v.closed || st.Seen == v.Version:
			st = signalState{Seen: v.Version}
		case st.Pending != v.Version:
			st.Pending, st.Since = v.Version, now
		case now-st.Since >= 600:
			if !slices.Contains(a.Muted, v.Ref) && !slices.ContainsFunc(a.Topics, func(t selfTopic) bool { return t.SignalRef == v.Ref && t.Snoozed }) && (next == nil || st.Since < states[next.Ref].Since) {
				next = v
			}
		}
		states[v.Ref] = st
	}
	a.Observed = states
	return next
}

// A signal never changes a user reminder or grants a tool permission. Only
// revisit an existing topic for the same object, not a fuzzy title match.
func (s *selfSession) selectSignal(v *selfSignal) int {
	a := &s.attention
	a.Observed[v.Ref] = signalState{Seen: v.Version}
	s.focus = v
	return slices.IndexFunc(a.Topics, func(t selfTopic) bool { return t.SignalRef == v.Ref && t.RealmID == v.RealmID })
}

func (s *selfSession) stillCurrent(old *selfSignal) bool {
	if old == nil {
		return true
	}
	v := s.signal(old.Ref)
	return v != nil && v.Version == old.Version
}

func (s *selfSession) syncSignals() {
	for i := range s.attention.Topics {
		t := &s.attention.Topics[i]
		if t.SignalRef == "" {
			continue
		}
		v := s.signal(t.SignalRef)
		if v == nil && !t.User {
			t.Title = "来源暂不可用"
			t.Due, t.Snoozed = 0, false
		}
		if v != nil && v.closed {
			t.Due, t.Snoozed = 0, false
		}
		if v != nil && v.Version == t.SignalVersion && !v.closed {
			continue
		}
		t.Draft, t.DraftAt, t.Note = "", 0, ""
		t.topicReview = topicReview{Checked: t.Checked}
		t.SignalVersion = ""
		if !t.User && !t.Snoozed {
			t.Due = 0
		}
	}
}

type observedProject struct{ realm, name, workspace string }

// Use the same business tag rules as capsules, but reject ambiguous ownership
// and unregistered workspaces instead of falling back to a default realm.
func (r *Repository) observedProjects(ctx context.Context, s *selfSession, realms []Realm, gov store.ProjectGovernanceConfig) (map[string]observedProject, error) {
	projects, err := r.store.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	tags, _, err := r.store.ReadAllProjectTags(ctx)
	if err != nil {
		return nil, err
	}
	brainTrust := r.selfBrainTrust(ctx, s)
	selfHosted := brainTrust == "self_hosted"
	out := map[string]observedProject{}
	// The desktop inbox and meetings store project_id, not the composite
	// table key. Count ambiguous aliases before excluding any sensitive row.
	aliases := map[string]string{}
	for _, p := range projects {
		key, _ := p["id"].(string)
		id, _ := p["project_id"].(string)
		name, _ := p["project_name"].(string)
		source, _ := p["source_id"].(string)
		conn, _ := p["connection_id"].(string)
		ws, _ := p["workspace"].(string)
		for _, alias := range []string{id, ws} {
			if alias == "" || strings.HasPrefix(alias, "project:") {
				continue
			}
			if old, ok := aliases[alias]; ok && old != key {
				aliases[alias] = ""
			} else {
				aliases[alias] = key
			}
		}
		if name == "" || ws == "" || name == ws || IsManagedNoosphereWorkspace(ws) || strings.Contains(normalizeCleanPath(ws), "/noosphere-self") {
			continue
		}
		if selfHosted {
			if len(store.MatchSensitivityRules(gov.SensitivityRules, key, ws, name)) > 0 {
				continue
			}
		} else if store.EvaluateSensitivity(gov, key, source, conn, ws, name, nil).Hit {
			continue
		}
		business, _ := store.ResolveProjectTags(tags, store.OfficeModeRegistry{}, key, id, source, conn, ws)
		if !selfHosted && brainTrust != "masked_gateway" && slices.Contains(business, "公司") {
			continue
		}
		business = slices.DeleteFunc(business, func(tag string) bool { return tag == store.OfficeTagLabel })
		owner := ""
		for _, rm := range realms {
			if rm.Archived {
				continue
			}
			rm.WorkspaceMounts = slices.DeleteFunc(slices.Clone(rm.WorkspaceMounts), func(m WorkspaceMount) bool { return !store.SameMachineScope(m.ConnectionID, "", conn, source) })
			if _, ok := resolveRealmForProjectFromRealms([]Realm{rm}, name, business, ws); !ok {
				continue
			}
			if owner != "" {
				owner = ""
				break
			}
			owner = rm.ID
		}
		if !slices.Contains(s.Realms, owner) || s.Sources[owner] == "" {
			continue
		}
		out[key] = observedProject{owner, name, ws}
	}
	for alias, key := range aliases {
		if p, ok := out[key]; ok {
			out[alias] = p
		}
	}
	return out, nil
}

func (r *Repository) selfSignals(ctx context.Context, s *selfSession, realms []Realm) error {
	s.Signals = nil
	if len(s.attention.Senses) == 0 || s.scopeLost {
		return nil
	}
	gov, err := r.store.ReadProjectGovernance(ctx)
	if err != nil {
		return err
	}
	plugins, _, err := loadJSONPref[map[string]bool](ctx, r.store, store.PrefPluginsEnabled)
	if err != nil {
		return err
	}
	disabled := func(key string) bool {
		if on, known := plugins[key]; known {
			return !on
		}
		return !store.DefaultPluginEnabled(key)
	}
	wanted := func(k string) bool { return slices.Contains(s.attention.Senses, k) }
	var projects map[string]observedProject
	if wanted("projects") || wanted("todos") || wanted("meetings") {
		projects, err = r.observedProjects(ctx, s, realms, gov)
		if err != nil {
			return err
		}
	}
	// ponytail: up to three recent objects per source and realm. Switch to an
	// indexed change feed if the chamber needs exhaustive delivery, not hints.
	counts := map[string]int{}
	add := func(kind, rid, source, id, text string) *selfSignal {
		key := rid + "\x00" + source
		if id == "" || counts[key] >= 3 || s.Sources[rid] == "" || !slices.Contains(s.Realms, rid) || store.EvaluateSensitivity(gov, "", "", "", "", text, nil).Hit {
			return nil
		}
		ref := fmt.Sprintf("%x", sha256.Sum256([]byte(key+"\x00"+id)))
		if s.signal(ref) != nil {
			return nil
		}
		text = trimRunes(strings.Join(strings.Fields(text), " "), 160)
		v := fmt.Sprintf("%x", sha256.Sum256([]byte(ref+"\x00"+text)))
		s.Signals = append(s.Signals, selfSignal{kind: kind, selfFact: selfFact{RealmID: rid, Source: source, Text: text}, Ref: ref, Version: v})
		counts[key]++
		return &s.Signals[len(s.Signals)-1]
	}
	now := r.now()
	since := now.AddDate(0, 0, -14)
	if wanted("projects") {
		rows, err := r.store.DB().QueryContext(ctx, `SELECT p.id, s.status, count(*)
			FROM sessions s JOIN projects p ON p.source_id=s.source_id AND p.project_id=s.project_id
			AND coalesce(p.connection_id,'')=coalesce(s.connection_id,'') AND p.workspace=s.workspace
			WHERE s.archived=0 AND s.ephemeral=0 AND s.updated_at>=? AND julianday(s.updated_at)>=julianday(?) AND s.title NOT LIKE '识海化身%' AND s.title NOT LIKE 'noosphere avatar%'
			GROUP BY p.id,s.status ORDER BY max(julianday(s.updated_at)) DESC,p.id,s.status`, since.Add(-24*time.Hour).UTC().Format(time.DateOnly), since.UTC().Format(time.RFC3339Nano))
		if err != nil {
			return err
		}
		stats := map[string][]string{}
		var order []string
		for rows.Next() {
			var key, status string
			var n int
			if err := rows.Scan(&key, &status, &n); err != nil {
				rows.Close()
				return err
			}
			switch status {
			case "running", "idle", "error", "failed", "waiting", "interrupted", "stopped":
				if len(stats[key]) == 0 {
					order = append(order, key)
				}
				stats[key] = append(stats[key], fmt.Sprintf("%s %d", status, n))
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, key := range order {
			p, ok := projects[key]
			if !ok || len(stats[key]) == 0 {
				continue
			}
			slices.Sort(stats[key])
			add("projects", p.realm, "项目会话", key, trimRunes(p.name, 48)+" · "+strings.Join(stats[key], "、"))
		}
	}
	if wanted("todos") {
		items, _, err := settingsapi.ListTodos(ctx, r.store)
		if err != nil {
			return err
		}
		for _, it := range items {
			p, ok := projects[it.ProjectKey]
			if !ok || store.EvaluateSensitivity(gov, "", "", "", it.SourcePath, it.Text, nil).Hit {
				continue
			}
			if it.Status == "done" {
				when, ok := parseAnyTimestamp(it.UpdatedAt)
				if !ok || when.Before(since) {
					continue
				}
			}
			if v := add("todos", p.realm, "个人待办", it.ID, fmt.Sprintf("%s · %s %s %s %s", trimRunes(p.name, 40), it.Status, it.Priority, normalizeScheduledDate(it.DueDate), it.Text)); v != nil {
				v.closed = it.Status == "done"
			}
		}
	}
	if wanted("meetings") && !disabled("workspace-meetings") {
		rows, err := r.store.DB().QueryContext(ctx, `SELECT m.value->>'id',coalesce(m.value->>'project_key',''),
			coalesce(m.value->>'workspace',''),coalesce(m.value->>'title',''),coalesce(json_array_length(m.value,'$.decisions'),0),
			(SELECT count(*) FROM json_each(m.value,'$.action_items') a WHERE coalesce(a.value->>'track_in_inbox',1)=1
			 AND a.value->>'status'='open' AND coalesce(nullif(a.value->>'project_key',''),m.value->>'project_key')=m.value->>'project_key')
			FROM workspace_preferences w,json_each(w.value) m WHERE w.key=? AND m.value->>'completed'=1
			AND date(m.value->>'meeting_date') BETWEEN date(?) AND date(?) ORDER BY m.value->>'meeting_date' DESC,m.value->>'id'`,
			meetings.PrefMeetingsRecords, since.Format(time.DateOnly), now.Format(time.DateOnly))
		if err != nil {
			return err
		}
		for rows.Next() {
			var id, key, ws, title string
			var decisions, open int
			if err := rows.Scan(&id, &key, &ws, &title, &decisions, &open); err != nil {
				rows.Close()
				return err
			}
			p, ok := projects[key]
			if !ok || (ws != "" && ws != p.workspace) || store.EvaluateSensitivity(gov, "", "", "", "", title, nil).Hit || isTestOrDemoMeeting(meetings.MeetingRecord{Title: title}) {
				continue
			}
			add("meetings", p.realm, "会议", id, fmt.Sprintf("%s · %s · 决议 %d 条，未完行动项 %d 条", trimRunes(p.name, 40), trimRunes(title, 70), decisions, open))
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	if wanted("calendar") {
		for _, rid := range s.Realms {
			rows, err := r.store.DB().QueryContext(ctx, `SELECT id,scheduled_date,title FROM noosphere_memories WHERE realm_id=? AND status='active' AND superseded_by_id='' AND (kind='event' OR time_blocking=1) AND scheduled_date BETWEEN ? AND ? ORDER BY scheduled_date,id LIMIT 3`, rid, now.Local().Format(time.DateOnly), now.Local().AddDate(0, 0, 14).Format(time.DateOnly))
			if err != nil {
				return err
			}
			for rows.Next() {
				var id, date, title string
				if err := rows.Scan(&id, &date, &title); err != nil {
					rows.Close()
					return err
				}
				add("calendar", rid, "日程", id, date+" · "+title)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
		}
	}
	if wanted("tools") {
		mounts, _, err := loadJSONPref[[]ToolMount](ctx, r.store, PrefToolMounts)
		if err != nil {
			return err
		}
		// Only select routing/status metadata. Approval bodies, URLs, secrets and
		// raw change payloads never enter this projection.
		rows, err := r.store.DB().QueryContext(ctx, `SELECT p.value->>'realm_id', p.value->>'connector_id', p.value->>'mount_id',
			coalesce(p.value->>'resource_id',''),coalesce(p.value->>'subtype_id',''),
			coalesce(nullif(p.value->>'dedupe_key',''),p.value->>'id')
			FROM workspace_preferences w,json_each(w.value) p WHERE w.key=? AND p.value->>'status'='pending'
			AND p.value->>'connector_id' IN ('gitlab_ci','web_sentinel','workspace_watch')
			AND p.value->>'mount_id'<>'' AND p.value->>'source_event_id'<>'' AND p.value->>'realm_id'<>''
			AND (p.value->>'autonomy_level'='L2' OR p.value->>'connector_id'='web_sentinel')
			AND coalesce(p.value->>'security_blocked_external',0)=0 AND coalesce(p.value->>'scope_relevance','')<>'out_of_scope'
			AND datetime(p.value->>'created_at') BETWEEN datetime(?) AND datetime(?)
			ORDER BY datetime(p.value->>'created_at') DESC,p.value->>'id'`, PrefPreFlightPacks, since.Format(time.RFC3339), now.Format(time.RFC3339))
		if err != nil {
			return err
		}
		defer rows.Close()
		labels := map[string]string{"gitlab_ci": "GitLab 流水线异常", "web_sentinel": "网页哨兵变化", "workspace_watch": "目录变化"}
		for rows.Next() {
			var rid, connector, mount, resource, subtype, id string
			if err := rows.Scan(&rid, &connector, &mount, &resource, &subtype, &id); err != nil {
				return err
			}
			if (connector == "gitlab_ci" && disabled("gitlab-ci-viewer")) || (connector == "web_sentinel" && disabled("web-sentinel")) {
				continue
			}
			for _, m := range mounts {
				if m.ID != mount || !m.Enabled || m.RealmID != rid || m.ConnectorID != connector {
					continue
				}
				if m.ResourceID != "*" && m.ResourceID != resource {
					continue
				}
				if m.SubtypeID != "" && m.SubtypeID != "*" && m.SubtypeID != subtype {
					continue
				}
				add("tools", rid, labels[connector], mount+"\x00"+id, labels[connector]+" · 待处理")
				break
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	slices.SortFunc(s.Signals, func(a, b selfSignal) int { return strings.Compare(a.Ref, b.Ref) })
	return nil
}
