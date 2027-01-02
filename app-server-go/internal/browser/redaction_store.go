package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/store"
)

// RedactionEventRecord represents one persisted browser redaction inspection event.
type RedactionEventRecord struct {
	ID           string            `json:"id"`
	CreatedAt    string            `json:"created_at"`
	CreatedAtMs  int64             `json:"created_at_ms"`
	AgentID      string            `json:"agent_id"`
	AgentName    string            `json:"agent_name"`
	SessionKey   string            `json:"session_key"`
	Channel      string            `json:"channel"` // browser.screenshot | browser.snapshot | browser.visual_check | browser.visual_guard | browser.run | browser.page_content
	Kind         string            `json:"kind"`    // screenshot | snapshot | page_content
	URL          string            `json:"url"`
	Domain       string            `json:"domain"`
	Title        string            `json:"title"`
	HitCount     int               `json:"hit_count"`
	UniqueValues int               `json:"unique_values"`
	Categories   map[string]int    `json:"categories"`
	Items        []RedactedHitItem `json:"items"`
}

// RedactionStatsQuery filters aggregated redaction statistics.
type RedactionStatsQuery struct {
	Days     int
	AgentID  string
	Category string // all | custom | secret | pii | selector
	Domain   string
	Search   string
	Limit    int
}

type RedactionDailyPoint struct {
	Date     string `json:"date"`
	Label    string `json:"label"`
	Redacted int    `json:"redacted"`
	Checked  int    `json:"checked"`
}

type RedactionFlowNode struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Hits     int    `json:"hits"`
	Checked  int    `json:"checked"`
	HitReqs  int    `json:"hit_requests"`
}

type RedactionFlowEdge struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Hits   int    `json:"hits"`
}

type RedactionSourceCard struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Kind        string `json:"kind"` // agent | domain | channel
	Checked     int    `json:"checked"`
	HitRequests int    `json:"hit_requests"`
	TotalHits   int    `json:"total_hits"`
}

type RedactionValueGroup struct {
	Placeholder   string   `json:"placeholder"`
	ValueHash     string   `json:"value_hash"`
	ValuePreview  string   `json:"value_preview"`
	Category      string   `json:"category"`
	CategoryGroup string   `json:"category_group"`
	CategoryLabel string   `json:"category_label"`
	RuleName      string   `json:"rule_name"`
	TotalHits     int      `json:"total_hits"`
	RequestCount  int      `json:"request_count"`
	Domains       []string `json:"domains"`
	LastSeenAt    string   `json:"last_seen_at"`
}

// RedactionStatsResponse powers the Magpie-inspired browser redaction dashboard UI.
type RedactionStatsResponse struct {
	Days             int                    `json:"days"`
	Enabled          bool                   `json:"enabled"`
	Scope            string                 `json:"scope"`
	RenderMode       string                 `json:"render_mode"`
	TotalRedacted    int                    `json:"total_redacted"`
	UniqueValues     int                    `json:"unique_values"`
	TotalChecked     int                    `json:"total_checked"`
	HitRequests      int                    `json:"hit_requests"`
	ScreenshotHits   int                    `json:"screenshot_hits"`
	TextHits         int                    `json:"text_hits"`
	FileHits         int                    `json:"file_hits"`
	ProtectedDomains int                    `json:"protected_domains"`
	DailySeries      []RedactionDailyPoint  `json:"daily_series"`
	FlowSources      []RedactionFlowNode    `json:"flow_sources"`
	FlowTargets      []RedactionFlowNode    `json:"flow_targets"`
	FlowEdges        []RedactionFlowEdge    `json:"flow_edges"`
	AgentCards       []RedactionSourceCard  `json:"agent_cards"`
	DomainCards      []RedactionSourceCard  `json:"domain_cards"`
	CategoryCounts   map[string]int         `json:"category_counts"`
	Agents           []string               `json:"agents"`
	Domains          []string               `json:"domains"`
	Events           []RedactionEventRecord `json:"events"`
	ValueGroups      []RedactionValueGroup  `json:"value_groups"`
}

func channelDisplayLabel(ch string) string {
	switch ch {
	case "browser.screenshot":
		return "浏览器截图"
	case "browser.snapshot":
		return "页面快照"
	case "browser.visual_check":
		return "视觉质检"
	case "browser.visual_guard":
		return "视觉守卫"
	case "browser.run":
		return "自主浏览"
	case "browser.page_content":
		return "页面正文"
	case "browser.external":
		return "外部通道"
	case "websentinel.event", "websentinel.agent", "websentinel.im", "websentinel.office_hub",
		"websentinel.scrape", "websentinel.ai_copilot", "websentinel.sniff", "websentinel.action",
		"websentinel.refresh", "websentinel.series":
		return "网页哨兵"
	case "file.sandbox":
		// Read-only legacy display label for historical audit records persisted before retirement.
		return "历史文档沙箱（已下线）"
	default:
		if ch == "" {
			return "浏览器"
		}
		return ch
	}
}

// RecordRedactionEvent persists a browser redaction inspection event to SQLite.
func RecordRedactionEvent(ctx context.Context, st *store.Store, ev RedactionEventRecord) error {
	if st == nil || st.DB() == nil {
		return nil
	}
	now := time.Now().UTC()
	if ev.ID == "" {
		ev.ID = fmt.Sprintf("red_%d_%s", now.UnixMilli(), randomShortID("e"))
	}
	if ev.CreatedAt == "" {
		ev.CreatedAt = now.Format(time.RFC3339Nano)
	}
	if ev.CreatedAtMs == 0 {
		ev.CreatedAtMs = now.UnixMilli()
	}
	if ev.Domain == "" {
		ev.Domain = ExtractDomain(ev.URL)
	}
	if ev.AgentName == "" {
		ev.AgentName = NormalizeAgentName(ev.AgentID)
	}
	if ev.Categories == nil {
		ev.Categories = map[string]int{}
	}
	if ev.Items == nil {
		ev.Items = []RedactedHitItem{}
	}
	catBytes, _ := json.Marshal(ev.Categories)
	itemBytes, _ := json.Marshal(ev.Items)

	_, err := st.DB().ExecContext(ctx, `
		INSERT INTO browser_redaction_events (
			id, created_at, created_at_ms, agent_id, agent_name, session_key,
			channel, kind, url, domain, title, hit_count, unique_values,
			categories_json, items_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ev.ID, ev.CreatedAt, ev.CreatedAtMs, ev.AgentID, ev.AgentName, ev.SessionKey,
		ev.Channel, ev.Kind, ev.URL, ev.Domain, ev.Title, ev.HitCount, ev.UniqueValues,
		string(catBytes), string(itemBytes),
	)
	if err != nil {
		return err
	}
	// Light background retention prune (> 90 days)
	cutoffMs := now.AddDate(0, 0, -90).UnixMilli()
	_, _ = st.DB().ExecContext(ctx, `DELETE FROM browser_redaction_events WHERE created_at_ms < ?`, cutoffMs)
	return nil
}

// ClearRedactionEvents deletes all stored browser redaction statistics records.
func ClearRedactionEvents(ctx context.Context, st *store.Store) error {
	if st == nil || st.DB() == nil {
		return nil
	}
	_, err := st.DB().ExecContext(ctx, `DELETE FROM browser_redaction_events`)
	return err
}

// QueryRedactionStats computes all hero counters, daily bars, flow graph, cards, and filtered logs.
func QueryRedactionStats(ctx context.Context, st *store.Store, cfg RedactionConfig, q RedactionStatsQuery) (*RedactionStatsResponse, error) {
	days := q.Days
	if days != 7 && days != 30 && days != 90 {
		days = 7
	}
	limit := q.Limit
	if limit <= 0 || limit > 300 {
		limit = 100
	}

	nowLocal := time.Now()
	startDay := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, nowLocal.Location()).AddDate(0, 0, -(days - 1))
	sinceMs := startDay.UnixMilli()

	resp := &RedactionStatsResponse{
		Days:           days,
		Enabled:        cfg.Enabled,
		Scope:          cfg.Scope,
		RenderMode:     cfg.RenderMode,
		DailySeries:    make([]RedactionDailyPoint, 0, days),
		FlowSources:    []RedactionFlowNode{},
		FlowTargets:    []RedactionFlowNode{},
		FlowEdges:      []RedactionFlowEdge{},
		AgentCards:     []RedactionSourceCard{},
		DomainCards:    []RedactionSourceCard{},
		CategoryCounts: map[string]int{"all": 0, "custom": 0, "secret": 0, "pii": 0, "selector": 0},
		Agents:         []string{},
		Domains:        []string{},
		Events:         []RedactionEventRecord{},
		ValueGroups:    []RedactionValueGroup{},
	}

	// Pre-seed every day slot so mini bar chart always renders exact days
	dayIndex := make(map[string]int, days)
	for i := 0; i < days; i++ {
		d := startDay.AddDate(0, 0, i)
		key := d.Format("2006-01-02")
		lbl := d.Format("01月02日")
		if i == days-1 {
			lbl = "今天"
		}
		dayIndex[key] = len(resp.DailySeries)
		resp.DailySeries = append(resp.DailySeries, RedactionDailyPoint{
			Date:  key,
			Label: lbl,
		})
	}

	if st == nil || st.DB() == nil {
		return resp, nil
	}

	rows, err := st.DB().QueryContext(ctx, `
		SELECT id, created_at, created_at_ms, agent_id, agent_name, session_key,
		       channel, kind, url, domain, title, hit_count, unique_values,
		       categories_json, items_json
		FROM browser_redaction_events
		WHERE created_at_ms >= ?
		ORDER BY created_at_ms DESC
		LIMIT 4000`, sinceMs)
	if err != nil {
		return resp, err
	}
	defer rows.Close()

	uniqueValSet := make(map[string]bool)
	domainSet := make(map[string]bool)
	agentSet := make(map[string]bool)
	sourceMap := make(map[string]*RedactionFlowNode)
	targetMap := make(map[string]*RedactionFlowNode)
	edgeMap := make(map[string]*RedactionFlowEdge)
	agentCardMap := make(map[string]*RedactionSourceCard)
	domainCardMap := make(map[string]*RedactionSourceCard)
	valGroupMap := make(map[string]*RedactionValueGroup)
	valDomains := make(map[string]map[string]bool)

	filterAgent := strings.TrimSpace(q.AgentID)
	filterDomain := strings.ToLower(strings.TrimSpace(q.Domain))
	filterCategory := strings.ToLower(strings.TrimSpace(q.Category))
	if filterCategory == "" {
		filterCategory = "all"
	}
	filterSearch := strings.ToLower(strings.TrimSpace(q.Search))

	for rows.Next() {
		var ev RedactionEventRecord
		var catJSON, itemsJSON string
		if scanErr := rows.Scan(
			&ev.ID, &ev.CreatedAt, &ev.CreatedAtMs, &ev.AgentID, &ev.AgentName, &ev.SessionKey,
			&ev.Channel, &ev.Kind, &ev.URL, &ev.Domain, &ev.Title, &ev.HitCount, &ev.UniqueValues,
			&catJSON, &itemsJSON,
		); scanErr != nil {
			continue
		}
		ev.Categories = map[string]int{}
		ev.Items = []RedactedHitItem{}
		_ = json.Unmarshal([]byte(catJSON), &ev.Categories)
		_ = json.Unmarshal([]byte(itemsJSON), &ev.Items)
		if ev.AgentName == "" {
			ev.AgentName = NormalizeAgentName(ev.AgentID)
		}

		// Global dashboard totals (within selected days window)
		resp.TotalChecked++
		resp.TotalRedacted += ev.HitCount
		if ev.HitCount > 0 {
			resp.HitRequests++
			switch ev.Kind {
			case "screenshot":
				resp.ScreenshotHits += ev.HitCount
			case "file", "office":
				resp.FileHits += ev.HitCount
			default:
				resp.TextHits += ev.HitCount
			}
			if ev.Domain != "" {
				domainSet[ev.Domain] = true
			}
		}
		if ev.AgentName != "" {
			agentSet[ev.AgentName] = true
		}

		// Daily bar bucket
		dayKey := time.UnixMilli(ev.CreatedAtMs).In(nowLocal.Location()).Format("2006-01-02")
		if idx, ok := dayIndex[dayKey]; ok {
			resp.DailySeries[idx].Checked++
			resp.DailySeries[idx].Redacted += ev.HitCount
		}

		// Flow nodes: Source = Agent (who triggered browser), Target = Channel / Model output
		srcID := ev.AgentName
		if srcID == "" {
			srcID = "Astrorder"
		}
		srcNode, ok := sourceMap[srcID]
		if !ok {
			srcNode = &RedactionFlowNode{ID: srcID, Label: srcID}
			sourceMap[srcID] = srcNode
		}
		srcNode.Checked++
		srcNode.Hits += ev.HitCount
		if ev.HitCount > 0 {
			srcNode.HitReqs++
		}

		tgtID := ev.Channel
		if tgtID == "" {
			tgtID = "browser.screenshot"
		}
		tgtNode, ok := targetMap[tgtID]
		if !ok {
			tgtNode = &RedactionFlowNode{ID: tgtID, Label: channelDisplayLabel(tgtID)}
			targetMap[tgtID] = tgtNode
		}
		tgtNode.Checked++
		tgtNode.Hits += ev.HitCount
		if ev.HitCount > 0 {
			tgtNode.HitReqs++
		}

		edgeKey := srcID + "->" + tgtID
		edge, ok := edgeMap[edgeKey]
		if !ok {
			edge = &RedactionFlowEdge{Source: srcID, Target: tgtID}
			edgeMap[edgeKey] = edge
		}
		edge.Hits += ev.HitCount

		// Agent cards
		ac, ok := agentCardMap[srcID]
		if !ok {
			ac = &RedactionSourceCard{ID: srcID, Label: srcID, Kind: "agent"}
			agentCardMap[srcID] = ac
		}
		ac.Checked++
		ac.TotalHits += ev.HitCount
		if ev.HitCount > 0 {
			ac.HitRequests++
		}

		// Domain cards
		if ev.Domain != "" {
			dc, ok := domainCardMap[ev.Domain]
			if !ok {
				dc = &RedactionSourceCard{ID: ev.Domain, Label: ev.Domain, Kind: "domain"}
				domainCardMap[ev.Domain] = dc
			}
			dc.Checked++
			dc.TotalHits += ev.HitCount
			if ev.HitCount > 0 {
				dc.HitRequests++
			}
		}

		// Category counts + unique value aggregation
		eventHasCategory := filterCategory == "all"
		for _, item := range ev.Items {
			uniqueValSet[item.Category+":"+item.ValueHash] = true
			resp.CategoryCounts["all"] += item.Count
			grp := item.CategoryGroup
			if grp == "" {
				grp, _ = categoryMeta(item.Category)
			}
			resp.CategoryCounts[grp] += item.Count
			if grp == filterCategory {
				eventHasCategory = true
			}

			// Aggregate value groups (respecting agent/domain/category/search filters)
			if filterAgent != "" && ev.AgentName != filterAgent && ev.AgentID != filterAgent {
				continue
			}
			if filterDomain != "" && strings.ToLower(ev.Domain) != filterDomain {
				continue
			}
			if filterCategory != "all" && grp != filterCategory {
				continue
			}
			if filterSearch != "" {
				hay := strings.ToLower(item.Placeholder + " " + item.ValuePreview + " " + item.RuleName + " " + item.CategoryLabel + " " + ev.Domain)
				if !strings.Contains(hay, filterSearch) {
					continue
				}
			}
			vgKey := item.Category + ":" + item.ValueHash
			vg, ok := valGroupMap[vgKey]
			if !ok {
				vg = &RedactionValueGroup{
					Placeholder:   item.Placeholder,
					ValueHash:     item.ValueHash,
					ValuePreview:  item.ValuePreview,
					Category:      item.Category,
					CategoryGroup: grp,
					CategoryLabel: item.CategoryLabel,
					RuleName:      item.RuleName,
					LastSeenAt:    ev.CreatedAt,
				}
				valGroupMap[vgKey] = vg
				valDomains[vgKey] = map[string]bool{}
			}
			vg.TotalHits += item.Count
			vg.RequestCount++
			if ev.Domain != "" {
				valDomains[vgKey][ev.Domain] = true
			}
		}

		// Filter event list
		if len(resp.Events) >= limit {
			continue
		}
		if filterAgent != "" && ev.AgentName != filterAgent && ev.AgentID != filterAgent {
			continue
		}
		if filterDomain != "" && strings.ToLower(ev.Domain) != filterDomain {
			continue
		}
		if !eventHasCategory {
			continue
		}
		if filterSearch != "" {
			matched := strings.Contains(strings.ToLower(ev.Domain+" "+ev.Title+" "+ev.URL+" "+ev.AgentName+" "+ev.Channel), filterSearch)
			if !matched {
				for _, item := range ev.Items {
					if strings.Contains(strings.ToLower(item.Placeholder+" "+item.ValuePreview+" "+item.RuleName+" "+item.CategoryLabel), filterSearch) {
						matched = true
						break
					}
				}
			}
			if !matched {
				continue
			}
		}
		resp.Events = append(resp.Events, ev)
	}

	resp.UniqueValues = len(uniqueValSet)
	resp.ProtectedDomains = len(domainSet)

	for a := range agentSet {
		resp.Agents = append(resp.Agents, a)
	}
	sort.Strings(resp.Agents)

	for d := range domainSet {
		resp.Domains = append(resp.Domains, d)
	}
	sort.Strings(resp.Domains)

	for _, n := range sourceMap {
		resp.FlowSources = append(resp.FlowSources, *n)
	}
	sort.Slice(resp.FlowSources, func(i, j int) bool {
		if resp.FlowSources[i].Hits != resp.FlowSources[j].Hits {
			return resp.FlowSources[i].Hits > resp.FlowSources[j].Hits
		}
		return resp.FlowSources[i].Checked > resp.FlowSources[j].Checked
	})

	for _, n := range targetMap {
		resp.FlowTargets = append(resp.FlowTargets, *n)
	}
	sort.Slice(resp.FlowTargets, func(i, j int) bool {
		if resp.FlowTargets[i].Hits != resp.FlowTargets[j].Hits {
			return resp.FlowTargets[i].Hits > resp.FlowTargets[j].Hits
		}
		return resp.FlowTargets[i].Checked > resp.FlowTargets[j].Checked
	})

	for _, e := range edgeMap {
		resp.FlowEdges = append(resp.FlowEdges, *e)
	}
	sort.Slice(resp.FlowEdges, func(i, j int) bool { return resp.FlowEdges[i].Hits > resp.FlowEdges[j].Hits })

	for _, ac := range agentCardMap {
		resp.AgentCards = append(resp.AgentCards, *ac)
	}
	sort.Slice(resp.AgentCards, func(i, j int) bool {
		if resp.AgentCards[i].TotalHits != resp.AgentCards[j].TotalHits {
			return resp.AgentCards[i].TotalHits > resp.AgentCards[j].TotalHits
		}
		return resp.AgentCards[i].Checked > resp.AgentCards[j].Checked
	})

	for _, dc := range domainCardMap {
		resp.DomainCards = append(resp.DomainCards, *dc)
	}
	sort.Slice(resp.DomainCards, func(i, j int) bool {
		if resp.DomainCards[i].TotalHits != resp.DomainCards[j].TotalHits {
			return resp.DomainCards[i].TotalHits > resp.DomainCards[j].TotalHits
		}
		return resp.DomainCards[i].Checked > resp.DomainCards[j].Checked
	})
	if len(resp.DomainCards) > 8 {
		resp.DomainCards = resp.DomainCards[:8]
	}

	for key, vg := range valGroupMap {
		doms := make([]string, 0, len(valDomains[key]))
		for d := range valDomains[key] {
			doms = append(doms, d)
		}
		sort.Strings(doms)
		vg.Domains = doms
		resp.ValueGroups = append(resp.ValueGroups, *vg)
	}
	sort.Slice(resp.ValueGroups, func(i, j int) bool {
		if resp.ValueGroups[i].TotalHits != resp.ValueGroups[j].TotalHits {
			return resp.ValueGroups[i].TotalHits > resp.ValueGroups[j].TotalHits
		}
		return resp.ValueGroups[i].LastSeenAt > resp.ValueGroups[j].LastSeenAt
	})
	if len(resp.ValueGroups) > 200 {
		resp.ValueGroups = resp.ValueGroups[:200]
	}

	return resp, nil
}
