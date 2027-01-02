package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestM2NoosphereAndInboxAndAvatarRoundtrips(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer m2-token" {
			http.Error(w, `{"detail":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/identity":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":       true,
				"identity": NoosphereIdentity{Name: "Luwei", Role: "Architect"},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/noosphere/identity":
			var id NoosphereIdentity
			_ = json.NewDecoder(r.Body).Decode(&id)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "identity": id})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/realms":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":    true,
				"items": []NoosphereRealm{{ID: "work", Slug: "work", Name: "Work"}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/realms":
			var realm NoosphereRealm
			_ = json.NewDecoder(r.Body).Decode(&realm)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "realm": realm})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/entities":
			var ent NoosphereEntity
			_ = json.NewDecoder(r.Body).Decode(&ent)
			ent.ID = "ent-1"
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "entity": ent})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/noosphere/entities" && r.URL.Query().Get("id") == "ent-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/relations":
			var rel NoosphereRelation
			_ = json.NewDecoder(r.Body).Decode(&rel)
			rel.ID = "rel-1"
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "relation": rel})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/noosphere/relations" && r.URL.Query().Get("id") == "rel-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/capture":
			var req NoosphereCaptureRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"memory": NoosphereMemory{ID: "mem-1", Title: req.Title, Content: req.Content, RealmID: req.RealmID},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/noosphere/memories":
			var req NoosphereCaptureRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"memory": NoosphereMemory{ID: req.ID, Title: req.Title, Content: req.Content},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/noosphere/memories" && r.URL.Query().Get("id") == "mem-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/principles":
			var p NoospherePrinciple
			_ = json.NewDecoder(r.Body).Decode(&p)
			p.ID = "pr-1"
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "principle": p})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/noosphere/principles" && r.URL.Query().Get("id") == "pr-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/proposals":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":    true,
				"items": []NoosphereProposal{{ID: "prop-1", Status: "pending", Summary: "Add rule"}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/proposals/resolve":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":       true,
				"proposal": NoosphereProposal{ID: "prop-1", Status: "accepted"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/proposals/batch-resolve":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "resolved": 3})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/assimilate":
			_ = json.NewEncoder(w).Encode(NoosphereAssimilateResponse{OK: true, RealmID: "work", CreatedProposals: 2})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/capsule":
			_ = json.NewEncoder(w).Encode(NoosphereCapsuleResponse{OK: true, RealmID: "work", Text: "# Capsule"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/mirror":
			_ = json.NewEncoder(w).Encode(NoosphereMirrorResponse{OK: true, Answer: "Looks good", Mode: "local"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/schedule-radar":
			_ = json.NewEncoder(w).Encode(NoosphereScheduleRadarResponse{OK: true, Days: 7, Items: []NoosphereScheduleHint{{Title: "Sync"}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/self/messages":
			if r.URL.Query().Get("summary") == "1" {
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "unread": 4})
				return
			}
			_ = json.NewEncoder(w).Encode(NoosphereSelfMessagesResponse{
				Items: []NoosphereSelfMessage{
					{ID: "sm-1", Role: "self", Title: "Morning", Body: "All green"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/self/messages/read":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/self/messages/reply":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/noosphere/self":
			_ = json.NewEncoder(w).Encode(NoosphereSelf{OK: true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/loops":
			_ = json.NewEncoder(w).Encode(NoosphereOpenLoopsResponse{OK: true, RealmID: "work", MyCommitments: []NoosphereOpenLoop{{ID: "lp-1"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/loops/resolve":
			_ = json.NewEncoder(w).Encode(NoosphereResolveLoopResponse{OK: true, LoopID: "lp-1", Action: "close", Closed: true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/briefings":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":    true,
				"items": []NoosphereBattleBriefing{{ID: "b-1", Title: "Q4 Review"}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/briefings/generate":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":       true,
				"briefing": NoosphereBattleBriefing{ID: "b-2", Title: "Launch"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/decisions":
			_ = json.NewEncoder(w).Encode(NoosphereDecisionsResponse{
				OK:    true,
				Items: []NoosphereDecisionRecord{{ID: "dec-1", Title: "Use Gio", Outcome: "pending"}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/decisions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":       true,
				"decision": NoosphereDecisionRecord{ID: "dec-2", Title: "Ship M2", Outcome: "pending"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/decisions/dec-2/calibrate":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":       true,
				"decision": NoosphereDecisionRecord{ID: "dec-2", Outcome: "accurate", Lesson: "Verify early"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/dream/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": []NoosphereDreamRun{{ID: "dr-1", Trigger: "manual"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/dream/run":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "run": NoosphereDreamRun{ID: "dr-2", Trigger: "manual"}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/council/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": []NoosphereCouncilRun{{ID: "cr-1", Prompt: "Go?"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/council/deliberate":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "run": NoosphereCouncilRun{ID: "cr-2", Matrix: NoosphereCouncilMatrix{Verdict: "Proceed"}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/preflight":
			_ = json.NewEncoder(w).Encode(NoospherePreFlightListResponse{
				OK:           true,
				PendingCount: 1,
				Items:        []NoospherePreFlightPack{{ID: "pf-1", Title: "Approve PO", Status: "pending"}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/preflight":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "pack": NoospherePreFlightPack{ID: "pf-2", Status: "pending"}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/preflight/pf-1/act":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "pack": NoospherePreFlightPack{ID: "pf-1", Status: "approved"}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/preflight/pf-1/reevaluate":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "pack": NoospherePreFlightPack{ID: "pf-1", Recommendation: "approve"}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/connectors":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "connectors": []NoosphereConnectorInfo{{ID: "oa", Name: "OA"}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/mounts":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": []NoosphereToolMount{{ID: "tm-1", ConnectorID: "oa"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/mounts":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "mount": NoosphereToolMount{ID: "tm-1", ConnectorID: "oa"}})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/noosphere/mounts/tm-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/knowledge":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": []NoosphereKnowledgeItem{{ID: "kn-1", Title: "SOP"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/knowledge":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "item": NoosphereKnowledgeItem{ID: "kn-1", Title: "SOP"}})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/noosphere/knowledge/kn-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/todos":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items":      []OfficeTodoItem{{ID: "td-1", Text: "Review PR", Status: "open"}},
				"open_count": 1,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/todos":
			_ = json.NewEncoder(w).Encode(OfficeTodoItem{ID: "td-2", Text: "Deploy", Status: "open"})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/todos/td-1":
			_ = json.NewEncoder(w).Encode(OfficeTodoItem{ID: "td-1", Status: "done"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/todos/td-1/feedback":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "item": OfficeTodoItem{ID: "td-1", LastDecision: "accept"}})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/todos/td-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/schedules":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []SessionSchedule{{ID: "sch-1", Title: "Daily"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/schedules/sch-1/run":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/schedules/sch-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/concierge/state":
			_ = json.NewEncoder(w).Encode(ConciergeLiveState{AvatarState: "idle", AvatarDisplayMode: "orb"})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/concierge/settings":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "state": ConciergeLiveState{AvatarState: "idle", AvatarDisplayMode: "mini"}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/concierge/avatar/display":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "state": ConciergeLiveState{AvatarDisplayMode: "mini", AvatarMiniCorner: "bottom-right"}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/concierge/utterance":
			_ = json.NewEncoder(w).Encode(ConciergeUtteranceResponse{OK: true, SpokenReply: "On it"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/concierge/decisions/resolve":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "state": ConciergeLiveState{AvatarState: "idle"}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/concierge/briefings/dismiss":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "state": ConciergeLiveState{AvatarState: "idle"}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/concierge/jobs/clear":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "state": ConciergeLiveState{AvatarState: "idle"}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/live/duplex/status":
			_ = json.NewEncoder(w).Encode(LiveDuplexStatus{Enabled: true, Ready: true, Configured: true, Model: "gemini-live"})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/plugins/settings":
			var p PluginSettingsPatch
			_ = json.NewDecoder(r.Body).Decode(&p)
			_ = json.NewEncoder(w).Encode(PluginSettingsView{Enabled: p.Enabled, Configs: p.Configs})
		default:
			http.Error(w, "unhandled: "+r.Method+" "+r.URL.String(), http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClientWithHTTP(srv.URL, "m2-token", srv.Client())
	ctx := context.Background()

	if id, err := c.GetNoosphereIdentity(ctx); err != nil || id.Name != "Luwei" {
		t.Fatalf("GetNoosphereIdentity: %+v err=%v", id, err)
	}
	if id, err := c.SaveNoosphereIdentity(ctx, NoosphereIdentity{Name: "Luwei2"}); err != nil || id.Name != "Luwei2" {
		t.Fatalf("SaveNoosphereIdentity: %+v err=%v", id, err)
	}
	if realms, err := c.ListNoosphereRealms(ctx); err != nil || len(realms) != 1 {
		t.Fatalf("ListNoosphereRealms: %+v err=%v", realms, err)
	}
	if _, err := c.UpsertNoosphereRealm(ctx, NoosphereRealm{ID: "life", Name: "Life"}); err != nil {
		t.Fatalf("UpsertNoosphereRealm: %v", err)
	}
	if ent, err := c.UpsertNoosphereEntity(ctx, NoosphereEntity{Name: "Astrorder"}); err != nil || ent.ID != "ent-1" {
		t.Fatalf("UpsertNoosphereEntity: %+v err=%v", ent, err)
	}
	if err := c.DeleteNoosphereEntity(ctx, "ent-1"); err != nil {
		t.Fatalf("DeleteNoosphereEntity: %v", err)
	}
	if rel, err := c.UpsertNoosphereRelation(ctx, NoosphereRelation{FromID: "a", ToID: "b", Rel: "owns"}); err != nil || rel.ID != "rel-1" {
		t.Fatalf("UpsertNoosphereRelation: %+v err=%v", rel, err)
	}
	if err := c.DeleteNoosphereRelation(ctx, "rel-1"); err != nil {
		t.Fatalf("DeleteNoosphereRelation: %v", err)
	}
	if mem, err := c.CaptureNoosphereMemory(ctx, NoosphereCaptureRequest{Title: "Note", Content: "Hi", RealmID: "work"}); err != nil || mem.ID != "mem-1" {
		t.Fatalf("CaptureNoosphereMemory: %+v err=%v", mem, err)
	}
	if _, err := c.UpdateNoosphereMemory(ctx, NoosphereCaptureRequest{ID: "mem-1", Title: "Note2", Content: "Updated"}); err != nil {
		t.Fatalf("UpdateNoosphereMemory: %v", err)
	}
	if err := c.DeleteNoosphereMemory(ctx, "mem-1"); err != nil {
		t.Fatalf("DeleteNoosphereMemory: %v", err)
	}
	if p, err := c.UpsertNoospherePrinciple(ctx, NoospherePrinciple{Statement: "Keep it simple"}); err != nil || p.ID != "pr-1" {
		t.Fatalf("UpsertNoospherePrinciple: %+v err=%v", p, err)
	}
	if err := c.DeleteNoospherePrinciple(ctx, "pr-1"); err != nil {
		t.Fatalf("DeleteNoospherePrinciple: %v", err)
	}
	if props, err := c.ListNoosphereProposals(ctx, "work", "pending"); err != nil || len(props) != 1 {
		t.Fatalf("ListNoosphereProposals: %+v err=%v", props, err)
	}
	if prop, err := c.ResolveNoosphereProposal(ctx, "prop-1", "accept", nil); err != nil || prop.Status != "accepted" {
		t.Fatalf("ResolveNoosphereProposal: %+v err=%v", prop, err)
	}
	if n, err := c.BatchResolveNoosphereProposals(ctx, "work", nil, true, "accept"); err != nil || n != 3 {
		t.Fatalf("BatchResolveNoosphereProposals: %d err=%v", n, err)
	}
	if as, err := c.AssimilateNoosphere(ctx, "work", "", false); err != nil || as.CreatedProposals != 2 {
		t.Fatalf("AssimilateNoosphere: %+v err=%v", as, err)
	}
	if capRes, err := c.GetNoosphereCapsule(ctx, "work", "astrorder", "m2", 4000); err != nil || capRes.Text != "# Capsule" {
		t.Fatalf("GetNoosphereCapsule: %+v err=%v", capRes, err)
	}
	if mir, err := c.MirrorNoosphere(ctx, NoosphereMirrorRequest{RealmID: "work", Prompt: "Check"}); err != nil || mir.Answer != "Looks good" {
		t.Fatalf("MirrorNoosphere: %+v err=%v", mir, err)
	}
	if sr, err := c.GetNoosphereScheduleRadar(ctx, "work", 7); err != nil || len(sr.Items) != 1 {
		t.Fatalf("GetNoosphereScheduleRadar: %+v err=%v", sr, err)
	}
	if unread, err := c.GetNoosphereSelfUnread(ctx); err != nil || unread != 4 {
		t.Fatalf("GetNoosphereSelfUnread: %d err=%v", unread, err)
	}
	if sm, err := c.ListNoosphereSelfMessages(ctx, 0, ""); err != nil || len(sm.Items) != 1 {
		t.Fatalf("ListNoosphereSelfMessages: %+v err=%v", sm, err)
	}
	if err := c.MarkNoosphereSelfMessageRead(ctx, "sm-1"); err != nil {
		t.Fatalf("MarkNoosphereSelfMessageRead: %v", err)
	}
	if err := c.ReplyNoosphereSelfMessage(ctx, "sm-1", "", "Got it"); err != nil {
		t.Fatalf("ReplyNoosphereSelfMessage: %v", err)
	}
	if _, err := c.UpdateNoosphereSelf(ctx, map[string]any{"action": "mark_all_read"}); err != nil {
		t.Fatalf("UpdateNoosphereSelf: %v", err)
	}
	if loops, err := c.GetNoosphereLoops(ctx, "work"); err != nil || len(loops.MyCommitments) != 1 {
		t.Fatalf("GetNoosphereLoops: %+v err=%v", loops, err)
	}
	if lr, err := c.ResolveNoosphereLoop(ctx, NoosphereResolveLoopRequest{LoopID: "lp-1", Action: "close"}); err != nil || !lr.Closed {
		t.Fatalf("ResolveNoosphereLoop: %+v err=%v", lr, err)
	}
	if bs, err := c.ListNoosphereBriefings(ctx, "work", 5); err != nil || len(bs) != 1 {
		t.Fatalf("ListNoosphereBriefings: %+v err=%v", bs, err)
	}
	if b, err := c.GenerateNoosphereBriefing(ctx, NoosphereGenerateBriefingRequest{RealmID: "work", Topic: "Launch"}); err != nil || b.ID != "b-2" {
		t.Fatalf("GenerateNoosphereBriefing: %+v err=%v", b, err)
	}
	if decs, err := c.ListNoosphereDecisions(ctx, "work", "open"); err != nil || len(decs.Items) != 1 {
		t.Fatalf("ListNoosphereDecisions: %+v err=%v", decs, err)
	}
	if dec, err := c.CreateNoosphereDecision(ctx, NoosphereCreateDecisionRequest{RealmID: "work", Title: "Ship M2", Verdict: "Go"}); err != nil || dec.ID != "dec-2" {
		t.Fatalf("CreateNoosphereDecision: %+v err=%v", dec, err)
	}
	if dec, err := c.CalibrateNoosphereDecision(ctx, "dec-2", "accurate", "Verify early"); err != nil || dec.Outcome != "accurate" {
		t.Fatalf("CalibrateNoosphereDecision: %+v err=%v", dec, err)
	}
	if drs, err := c.ListNoosphereDreamRuns(ctx, "work", 5); err != nil || len(drs) != 1 {
		t.Fatalf("ListNoosphereDreamRuns: %+v err=%v", drs, err)
	}
	if dr, err := c.RunNoosphereDream(ctx, "work", true); err != nil || dr.ID != "dr-2" {
		t.Fatalf("RunNoosphereDream: %+v err=%v", dr, err)
	}
	if crs, err := c.ListNoosphereCouncilRuns(ctx, "work", 5); err != nil || len(crs) != 1 {
		t.Fatalf("ListNoosphereCouncilRuns: %+v err=%v", crs, err)
	}
	if cr, err := c.DeliberateNoosphereCouncil(ctx, "work", "Go?", "deep", ""); err != nil || cr.ID != "cr-2" {
		t.Fatalf("DeliberateNoosphereCouncil: %+v err=%v", cr, err)
	}
	if pfs, err := c.ListNoospherePreFlights(ctx, "work", "pending", 10); err != nil || pfs.PendingCount != 1 {
		t.Fatalf("ListNoospherePreFlights: %+v err=%v", pfs, err)
	}
	if pf, err := c.CreateNoospherePreFlight(ctx, NoosphereCreatePreFlightRequest{Title: "Check", Summary: "Details"}); err != nil || pf.ID != "pf-2" {
		t.Fatalf("CreateNoospherePreFlight: %+v err=%v", pf, err)
	}
	if pf, err := c.ActOnNoospherePreFlight(ctx, "pf-1", NoospherePreFlightActRequest{Action: "approve"}); err != nil || pf.Status != "approved" {
		t.Fatalf("ActOnNoospherePreFlight: %+v err=%v", pf, err)
	}
	if pf, err := c.ReevaluateNoospherePreFlight(ctx, "pf-1", "quick", false); err != nil || pf.Recommendation != "approve" {
		t.Fatalf("ReevaluateNoospherePreFlight: %+v err=%v", pf, err)
	}
	if conns, err := c.ListNoosphereConnectors(ctx); err != nil || len(conns) != 1 {
		t.Fatalf("ListNoosphereConnectors: %+v err=%v", conns, err)
	}
	if tms, err := c.ListNoosphereToolMounts(ctx, "work"); err != nil || len(tms) != 1 {
		t.Fatalf("ListNoosphereToolMounts: %+v err=%v", tms, err)
	}
	if _, err := c.UpsertNoosphereToolMount(ctx, NoosphereToolMount{ConnectorID: "oa"}); err != nil {
		t.Fatalf("UpsertNoosphereToolMount: %v", err)
	}
	if err := c.DeleteNoosphereToolMount(ctx, "tm-1"); err != nil {
		t.Fatalf("DeleteNoosphereToolMount: %v", err)
	}
	if kns, err := c.ListNoosphereKnowledge(ctx, "work", "sop", "active", "SOP", 10); err != nil || len(kns) != 1 {
		t.Fatalf("ListNoosphereKnowledge: %+v err=%v", kns, err)
	}
	if _, err := c.UpsertNoosphereKnowledge(ctx, NoosphereKnowledgeItem{Title: "SOP"}); err != nil {
		t.Fatalf("UpsertNoosphereKnowledge: %v", err)
	}
	if err := c.DeleteNoosphereKnowledge(ctx, "kn-1"); err != nil {
		t.Fatalf("DeleteNoosphereKnowledge: %v", err)
	}
	if todos, open, err := c.ListTodos(ctx); err != nil || len(todos) != 1 || open != 1 {
		t.Fatalf("ListTodos: %+v open=%d err=%v", todos, open, err)
	}
	if td, err := c.CreateTodo(ctx, OfficeTodoItem{Text: "Deploy"}); err != nil || td.ID != "td-2" {
		t.Fatalf("CreateTodo: %+v err=%v", td, err)
	}
	doneStr := "done"
	if td, err := c.PatchTodo(ctx, "td-1", OfficeTodoPatchRequest{Status: &doneStr}); err != nil || td.Status != "done" {
		t.Fatalf("PatchTodo: %+v err=%v", td, err)
	}
	if td, err := c.SubmitTodoFeedback(ctx, "td-1", TodoFeedbackRequest{Decision: "accept"}); err != nil || td.LastDecision != "accept" {
		t.Fatalf("SubmitTodoFeedback: %+v err=%v", td, err)
	}
	if err := c.DeleteTodo(ctx, "td-1"); err != nil {
		t.Fatalf("DeleteTodo: %v", err)
	}
	if schs, err := c.ListAllSchedules(ctx); err != nil || len(schs) != 1 {
		t.Fatalf("ListAllSchedules: %+v err=%v", schs, err)
	}
	if err := c.RunScheduleNow(ctx, "sch-1"); err != nil {
		t.Fatalf("RunScheduleNow: %v", err)
	}
	if err := c.DeleteSchedule(ctx, "sch-1"); err != nil {
		t.Fatalf("DeleteSchedule: %v", err)
	}
	if cs, err := c.GetConciergeState(ctx); err != nil || cs.AvatarDisplayMode != "orb" {
		t.Fatalf("GetConciergeState: %+v err=%v", cs, err)
	}
	if cs, err := c.UpdateConciergeSettings(ctx, map[string]any{"avatar_display_mode": "mini"}); err != nil || cs.AvatarDisplayMode != "mini" {
		t.Fatalf("UpdateConciergeSettings: %+v err=%v", cs, err)
	}
	if cs, err := c.SetConciergeAvatarDisplay(ctx, "mini", "bottom-right", true); err != nil || cs.AvatarDisplayMode != "mini" {
		t.Fatalf("SetConciergeAvatarDisplay: %+v err=%v", cs, err)
	}
	if utt, err := c.SendConciergeUtterance(ctx, ConciergeUtteranceRequest{Text: "Hello"}); err != nil || utt.SpokenReply != "On it" {
		t.Fatalf("SendConciergeUtterance: %+v err=%v", utt, err)
	}
	if _, err := c.ResolveConciergeDecision(ctx, "d1", "approve", "ok"); err != nil {
		t.Fatalf("ResolveConciergeDecision: %v", err)
	}
	if _, err := c.DismissConciergeBriefing(ctx, "b1"); err != nil {
		t.Fatalf("DismissConciergeBriefing: %v", err)
	}
	if _, err := c.ClearConciergeJobs(ctx); err != nil {
		t.Fatalf("ClearConciergeJobs: %v", err)
	}
	if ld, err := c.GetLiveDuplexStatus(ctx); err != nil || !ld.Ready {
		t.Fatalf("GetLiveDuplexStatus: %+v err=%v", ld, err)
	}
	if ps, err := c.SetNoosphereAvatarEnabled(ctx, true); err != nil || !ps.Enabled["workspace-noosphere-avatar"] {
		t.Fatalf("SetNoosphereAvatarEnabled: %+v err=%v", ps, err)
	}
}

func TestM2MeetingsAndAudioRoundtrips(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/meetings":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []MeetingRecord{{ID: "m-1", Title: "Weekly Sync", Attachments: []MeetingAttachment{{ID: "aud-1", URL: "/api/v1/attachments/aud-1"}}}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/meetings":
			var rec MeetingRecord
			_ = json.NewDecoder(r.Body).Decode(&rec)
			_ = json.NewEncoder(w).Encode(rec)
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/meetings" && r.URL.Query().Get("id") == "m-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/meetings/summarize":
			_ = json.NewEncoder(w).Encode(MeetingSummarizeResponse{Title: "Weekly Sync", Summary: "Key outcomes", Decisions: []string{"Ship M2"}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/meetings/triage":
			_ = json.NewEncoder(w).Encode(map[string]any{"should_refresh": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/meetings/action-items":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items":      []MeetingActionItem{{ID: "ai-1", MeetingID: "m-1", Text: "Follow up", Status: "open"}},
				"open_count": 1,
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/meetings/action-items":
			var req MeetingActionItemPatchRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			st := "open"
			if req.Status != nil {
				st = *req.Status
			}
			_ = json.NewEncoder(w).Encode(MeetingActionItem{ID: req.ItemID, MeetingID: req.MeetingID, Status: st})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/meetings/action-items":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/meetings/action-items/feedback":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "item": MeetingActionItem{ID: "ai-1", LastDecision: "accept"}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/meetings/settings":
			_ = json.NewEncoder(w).Encode(MeetingSettings{ModelSource: "global", SummaryStyle: "concise"})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/meetings/settings":
			var s MeetingSettings
			_ = json.NewDecoder(r.Body).Decode(&s)
			_ = json.NewEncoder(w).Encode(s)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/meetings/settings/test":
			_ = json.NewEncoder(w).Encode(MeetingSettingsTestResponse{OK: true, Model: "gpt-5"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/audio/native-recording/status":
			_ = json.NewEncoder(w).Encode(NativeRecordingStatus{State: "idle"})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/audio/native-recording/"):
			action := strings.TrimPrefix(r.URL.Path, "/api/v1/audio/native-recording/")
			st := "recording"
			if action == "pause" {
				st = "paused"
			} else if action == "stop" {
				st = "idle"
			}
			_ = json.NewEncoder(w).Encode(NativeRecordingStatus{State: st, MeetingID: "m-rec"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/audio/native-dictation/start":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/audio/native-dictation/stop":
			_ = json.NewEncoder(w).Encode(NativeDictationStopResult{Text: "hello dictation", DurationSec: 2.5})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/audio/companions":
			_ = json.NewEncoder(w).Encode(AudioCompanionsResponse{
				BinaryAvailable: true,
				Companions:      []AudioCompanionInfo{{ID: "comp-1", Name: "Workstation", SystemAudioSupported: true}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/attachments/aud-1":
			_, _ = w.Write([]byte("RIFFWAVE"))
		case r.URL.Path == "/api/v1/audio/local-plugin" || r.URL.Path == "/api/v1/audio/voiceprint-plugin" || r.URL.Path == "/api/v1/audio/tts-plugin":
			_ = json.NewEncoder(w).Encode(AudioPluginStatus{Enabled: true, State: "ready", Available: true})
		case r.URL.Path == "/api/v1/audio/tts-config":
			_ = json.NewEncoder(w).Encode(map[string]any{"voice": "zh-CN-Xiaoxiao"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/audio/speaker-profiles":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []SpeakerProfile{{ID: "sp-1", Name: "Alice"}}})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/audio/speaker-profiles":
			_ = json.NewEncoder(w).Encode(SpeakerProfile{ID: "sp-1", Name: "Alice Chen"})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/audio/speaker-profiles" && r.URL.Query().Get("id") == "sp-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/audio/transcribe-meeting":
			f, hdr, err := r.FormFile("file")
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			b, _ := io.ReadAll(f)
			_ = f.Close()
			_ = json.NewEncoder(w).Encode(MeetingTranscribeResponse{
				SessionID: "tr-1",
				Text:      hdr.Filename + ":" + string(b),
			})
		default:
			http.Error(w, "unhandled: "+r.Method+" "+r.URL.String(), http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClientWithHTTP(srv.URL, "m2-token", srv.Client())
	ctx := context.Background()

	ms, err := c.ListMeetings(ctx)
	if err != nil || len(ms) != 1 || ms[0].ID != "m-1" {
		t.Fatalf("ListMeetings: %+v err=%v", ms, err)
	}
	if m, err := c.GetMeeting(ctx, "m-1"); err != nil || m.Title != "Weekly Sync" {
		t.Fatalf("GetMeeting: %+v err=%v", m, err)
	}
	if _, err := c.GetMeeting(ctx, "missing"); err == nil {
		t.Fatal("expected not-found error from GetMeeting")
	}
	if m, err := c.SaveMeeting(ctx, MeetingRecord{ID: "m-2", Title: "Design"}); err != nil || m.ID != "m-2" {
		t.Fatalf("SaveMeeting: %+v err=%v", m, err)
	}
	if err := c.DeleteMeeting(ctx, "m-1"); err != nil {
		t.Fatalf("DeleteMeeting: %v", err)
	}
	if sum, err := c.SummarizeMeeting(ctx, MeetingSummarizeRequest{Title: "Weekly Sync", Transcript: "..."}); err != nil || len(sum.Decisions) != 1 {
		t.Fatalf("SummarizeMeeting: %+v err=%v", sum, err)
	}
	if _, err := c.TriageMeeting(ctx, "Weekly", "", "hello", 0); err != nil {
		t.Fatalf("TriageMeeting: %v", err)
	}
	if items, open, err := c.ListMeetingActionItems(ctx, "open"); err != nil || len(items) != 1 || open != 1 {
		t.Fatalf("ListMeetingActionItems: %+v open=%d err=%v", items, open, err)
	}
	if ai, err := c.ToggleMeetingActionItem(ctx, "m-1", "ai-1", true); err != nil || ai.Status != "done" {
		t.Fatalf("ToggleMeetingActionItem: %+v err=%v", ai, err)
	}
	if ai, err := c.SubmitMeetingActionFeedback(ctx, MeetingActionItemFeedbackRequest{MeetingID: "m-1", ItemID: "ai-1", Decision: "accept"}); err != nil || ai.LastDecision != "accept" {
		t.Fatalf("SubmitMeetingActionFeedback: %+v err=%v", ai, err)
	}
	if err := c.DeleteMeetingActionItem(ctx, "m-1", "ai-1"); err != nil {
		t.Fatalf("DeleteMeetingActionItem: %v", err)
	}
	if s, err := c.GetMeetingSettings(ctx); err != nil || s.ModelSource != "global" {
		t.Fatalf("GetMeetingSettings: %+v err=%v", s, err)
	}
	if s, err := c.SaveMeetingSettings(ctx, MeetingSettings{ModelSource: "custom"}); err != nil || s.ModelSource != "custom" {
		t.Fatalf("SaveMeetingSettings: %+v err=%v", s, err)
	}
	if tr, err := c.TestMeetingSettings(ctx, nil); err != nil || !tr.OK {
		t.Fatalf("TestMeetingSettings: %+v err=%v", tr, err)
	}
	if st, err := c.GetNativeRecordingStatus(ctx); err != nil || st.State != "idle" {
		t.Fatalf("GetNativeRecordingStatus: %+v err=%v", st, err)
	}
	if st, err := c.StartNativeRecording(ctx, NativeRecordingStartRequest{Mode: "system"}); err != nil || st.State != "recording" {
		t.Fatalf("StartNativeRecording: %+v err=%v", st, err)
	}
	if st, err := c.PauseNativeRecording(ctx); err != nil || st.State != "paused" {
		t.Fatalf("PauseNativeRecording: %+v err=%v", st, err)
	}
	if _, err := c.ResumeNativeRecording(ctx); err != nil {
		t.Fatalf("ResumeNativeRecording: %v", err)
	}
	if _, err := c.BookmarkNativeRecording(ctx); err != nil {
		t.Fatalf("BookmarkNativeRecording: %v", err)
	}
	if st, err := c.StopNativeRecording(ctx); err != nil || st.State != "idle" {
		t.Fatalf("StopNativeRecording: %+v err=%v", st, err)
	}
	if err := c.StartNativeDictation(ctx); err != nil {
		t.Fatalf("StartNativeDictation: %v", err)
	}
	if dr, err := c.StopNativeDictation(ctx); err != nil || dr.Text != "hello dictation" {
		t.Fatalf("StopNativeDictation: %+v err=%v", dr, err)
	}
	if comps, err := c.ListAudioCompanions(ctx); err != nil || !comps.BinaryAvailable || len(comps.Companions) != 1 {
		t.Fatalf("ListAudioCompanions: %+v err=%v", comps, err)
	}
	if got := c.CompanionDownloadURL(); got != srv.URL+"/api/v1/audio/companion/download" {
		t.Fatalf("CompanionDownloadURL = %q", got)
	}
	if got := c.MeetingAudioURL("/api/v1/attachments/aud-1"); got != srv.URL+"/api/v1/attachments/aud-1" {
		t.Fatalf("MeetingAudioURL = %q", got)
	}
	if raw, err := c.FetchMeetingAudio(ctx, "/api/v1/attachments/aud-1"); err != nil || string(raw) != "RIFFWAVE" {
		t.Fatalf("FetchMeetingAudio: %q err=%v", string(raw), err)
	}
	if p, err := c.GetLocalVoicePlugin(ctx); err != nil || !p.Enabled {
		t.Fatalf("GetLocalVoicePlugin: %+v err=%v", p, err)
	}
	if _, err := c.SetLocalVoicePlugin(ctx, true); err != nil {
		t.Fatalf("SetLocalVoicePlugin: %v", err)
	}
	if _, err := c.GetVoiceprintPlugin(ctx); err != nil {
		t.Fatalf("GetVoiceprintPlugin: %v", err)
	}
	if _, err := c.SetVoiceprintPlugin(ctx, true); err != nil {
		t.Fatalf("SetVoiceprintPlugin: %v", err)
	}
	if _, err := c.GetLocalTTSPlugin(ctx); err != nil {
		t.Fatalf("GetLocalTTSPlugin: %v", err)
	}
	if _, err := c.SetLocalTTSPlugin(ctx, true); err != nil {
		t.Fatalf("SetLocalTTSPlugin: %v", err)
	}
	if _, err := c.GetTTSConfig(ctx); err != nil {
		t.Fatalf("GetTTSConfig: %v", err)
	}
	if _, err := c.UpdateTTSConfig(ctx, map[string]any{"voice": "zh"}); err != nil {
		t.Fatalf("UpdateTTSConfig: %v", err)
	}
	if sps, err := c.ListSpeakerProfiles(ctx); err != nil || len(sps) != 1 {
		t.Fatalf("ListSpeakerProfiles: %+v err=%v", sps, err)
	}
	if sp, err := c.RenameSpeakerProfile(ctx, "sp-1", "Alice Chen"); err != nil || sp.Name != "Alice Chen" {
		t.Fatalf("RenameSpeakerProfile: %+v err=%v", sp, err)
	}
	if err := c.DeleteSpeakerProfile(ctx, "sp-1"); err != nil {
		t.Fatalf("DeleteSpeakerProfile: %v", err)
	}
	if tr, err := c.TranscribeMeetingAudio(ctx, "clip.wav", []byte("PCM")); err != nil || tr.Text != "clip.wav:PCM" {
		t.Fatalf("TranscribeMeetingAudio: %+v err=%v", tr, err)
	}
}

func TestM2Settings13TabsRoundtrips(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/office/profile":
			_ = json.NewEncoder(w).Encode(OfficePersonaProfile{DisplayName: "Luwei", WritingStyle: "concise_exec"})
		case r.URL.Path == "/api/v1/office/routing":
			_ = json.NewEncoder(w).Encode(OfficeCommandCenterSettings{Enabled: true, SessionKey: "agy-1::s-1"})
		case r.URL.Path == "/api/v1/office/governance":
			_ = json.NewEncoder(w).Encode(map[string]any{"enabled": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/services/providers":
			_ = json.NewEncoder(w).Encode(AIProvidersConfig{DefaultProviderID: "p-1", DefaultModel: "gpt-5"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/services/providers":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"config":   AIProvidersConfig{DefaultProviderID: "p-1"},
				"provider": AIProviderPublic{ID: "p-1", Name: "OpenAI", Protocol: "openai"},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/services/providers/p-1":
			_ = json.NewEncoder(w).Encode(AIProvidersConfig{})
		case r.URL.Path == "/api/v1/services/providers/default" || r.URL.Path == "/api/v1/services/providers/embedding":
			_ = json.NewEncoder(w).Encode(AIProvidersConfig{DefaultProviderID: "p-1"})
		case r.URL.Path == "/api/v1/services/providers/models":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "models": []string{"gpt-5", "o3"}})
		case r.URL.Path == "/api/v1/services/providers/test":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.URL.Path == "/api/v1/services/llm/config":
			_ = json.NewEncoder(w).Encode(HelperLLMConfig{Configured: true, Model: "gemini-flash"})
		case r.URL.Path == "/api/v1/services/llm/test":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.URL.Path == "/api/v1/services/kernels/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"app": map[string]any{"running": true}})
		case r.URL.Path == "/api/v1/services/kernels/operations" || r.URL.Path == "/api/v1/services/kernels/operations/op-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "op-1", "status": "done"})
		case r.URL.Path == "/api/v1/services/browser/config" || r.URL.Path == "/api/v1/codex-desktop/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/secrets":
			_ = json.NewEncoder(w).Encode(SecretsListResponse{Items: []SecretView{{ID: "sec-1", Slug: "gh", Name: "GitHub"}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/secrets/sec-1":
			_ = json.NewEncoder(w).Encode(SecretView{ID: "sec-1", Slug: "gh", Name: "GitHub"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/secrets":
			_ = json.NewEncoder(w).Encode(SecretView{ID: "sec-2", Slug: "wx", Name: "WeChat"})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/secrets/sec-1":
			_ = json.NewEncoder(w).Encode(SecretView{ID: "sec-1", Name: "GitHub Prod"})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/secrets/sec-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/secrets/sec-1/test":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/secrets/audit":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []SecretAuditRecord{{ID: "au-1", SecretID: "sec-1", Allowed: true}}})
		case r.URL.Path == "/api/v1/browser/redaction/config":
			_ = json.NewEncoder(w).Encode(BrowserRedactionConfig{Enabled: true, Scope: "all"})
		case r.URL.Path == "/api/v1/browser/redaction/stats":
			_ = json.NewEncoder(w).Encode(map[string]any{"redacted_count": 5})
		case r.URL.Path == "/api/v1/browser/redaction/test":
			_ = json.NewEncoder(w).Encode(BrowserRedactionTestResult{Redacted: "[EMAIL]", Changed: true, HitCount: 1})
		case r.URL.Path == "/api/v1/browser/redaction/events":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{{"host": "oa.example.com"}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/integrations":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []IntegrationItem{{ID: "int-1", Name: "Linear", URL: "https://linear.app"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/integrations":
			_ = json.NewEncoder(w).Encode(map[string]any{"item": IntegrationItem{ID: "int-2", Name: "Jira"}})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/integrations/int-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"item": IntegrationItem{ID: "int-1", Name: "Linear App"}})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/integrations/int-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.URL.Path == "/api/v1/integrations/fetch-meta":
			_ = json.NewEncoder(w).Encode(map[string]any{"title": "Linear"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/plugins/settings":
			_ = json.NewEncoder(w).Encode(PluginSettingsView{
				Enabled: map[string]bool{"workspace-digest": true},
				Configs: map[string]map[string]any{"client:shortcuts": {"settings": "Ctrl+Shift+,"}},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/plugins/settings":
			_ = json.NewEncoder(w).Encode(PluginSettingsView{Enabled: map[string]bool{"workspace-digest": true}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/extensions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []PluginSummary{{ID: "im-bridge", Name: "IM Bridge", Enabled: true}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/extensions/im-bridge/enable":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if _, granted := body["grant_permissions"]; !granted {
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"requires_permission_grant": true,
					"pending_permissions":       []string{"network:outbound", "secrets:read"},
					"detail":                    "permissions required",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(SetExtensionEnabledResult{
				Item: &PluginSummary{ID: "im-bridge", Enabled: true},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/extensions/im-bridge/restart":
			_ = json.NewEncoder(w).Encode(map[string]any{"item": PluginSummary{ID: "im-bridge", RuntimeState: "ready"}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/extensions/reload":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []PluginSummary{{ID: "im-bridge"}}})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/extensions/ext-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/extensions/install":
			_ = json.NewEncoder(w).Encode(map[string]any{"item": PluginSummary{ID: "ext-local"}})
		case r.URL.Path == "/api/v1/extensions/im-bridge/config":
			_ = json.NewEncoder(w).Encode(ExtensionConfigResponse{PluginID: "im-bridge", Values: map[string]any{"port": 8080}})
		case r.URL.Path == "/api/v1/extensions/marketplace":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []MarketplacePluginEntry{{ID: "mp-1", Official: true}}})
		case r.URL.Path == "/api/v1/telemetry/client-perf":
			_ = json.NewEncoder(w).Encode(ClientPerfSummary{ClientCount: 2})
		case r.URL.Path == "/api/v1/telemetry/client-perf/dashboard":
			_ = json.NewEncoder(w).Encode(map[string]any{"fps_avg": 60})
		case strings.HasPrefix(r.URL.Path, "/api/v1/services/updates/"):
			_ = json.NewEncoder(w).Encode(AppUpdateStatus{CurrentVersion: "0.2.0", UpdateAvailable: true})
		case r.URL.Path == "/api/v1/connections":
			_ = json.NewEncoder(w).Encode(ConnectionsSnapshot{SSH: []SSHConnectionRecord{{ID: "ssh-1", Host: "10.0.0.2"}}})
		case r.URL.Path == "/api/v1/environments":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []EnvironmentInfo{{ID: "local", Kind: "local", Name: "Local"}}})
		case strings.HasPrefix(r.URL.Path, "/api/v1/environments/") || strings.HasPrefix(r.URL.Path, "/api/v1/connections/ssh"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.URL.Path == "/api/v1/skills/targets":
			_ = json.NewEncoder(w).Encode(map[string]any{"targets": []CapabilityTarget{{ID: "local", Name: "Local"}}})
		case r.URL.Path == "/api/v1/skills/target/local":
			_ = json.NewEncoder(w).Encode(map[string]any{"target_id": "local", "skills": []SessionSkill{{Name: "go-test"}}})
		case r.URL.Path == "/api/v1/skills/search" || r.URL.Path == "/api/v1/skills/install" || r.URL.Path == "/api/v1/skills/remove":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.URL.Path == "/api/v1/toolchain/targets":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []ToolchainTarget{{ID: "local", Kind: "local", Name: "本机"}}})
		case r.URL.Path == "/api/v1/toolchain/status":
			_ = json.NewEncoder(w).Encode(ToolchainReport{
				EnvironmentID: r.URL.Query().Get("environment"),
				TargetKind:    "local",
				TargetName:    "本机",
				OS:            "windows",
				Arch:          "amd64",
				Items:         []ToolchainItemStatus{{ID: "uv", Kind: "tool", Group: "core", Name: "uv", Installed: false, Readiness: "missing"}},
			})
		case r.URL.Path == "/api/v1/toolchain/agent-engines":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.URL.Path == "/api/v1/toolchain/network":
			_ = json.NewEncoder(w).Encode(ToolchainNetworkSettings{Default: ToolchainNetworkProfile{ProxyURL: "http://127.0.0.1:7890", Mirror: "cn"}})
		case r.URL.Path == "/api/v1/toolchain/install/jobs" && r.Method == http.MethodPost:
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(ToolchainInstallJob{ID: "job-1", Title: "安装 uv", EnvironmentID: "local", ToolIDs: []string{"uv"}, Status: "running", Total: 1})
		case r.URL.Path == "/api/v1/toolchain/install/jobs" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []ToolchainInstallJob{{ID: "job-1", Status: "completed"}}})
		case r.URL.Path == "/api/v1/toolchain/install/jobs/job-1" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(ToolchainInstallJob{ID: "job-1", Status: "completed", Detail: "安装结束：成功 1，失败 0"})
		case r.URL.Path == "/api/v1/toolchain/install/jobs/job-1/cancel" && r.Method == http.MethodPost:
			_ = json.NewEncoder(w).Encode(ToolchainInstallJob{ID: "job-1", Status: "cancelled"})
		case r.URL.Path == "/api/v1/toolchain/validate" && r.Method == http.MethodPost:
			_ = json.NewEncoder(w).Encode(ToolchainValidateResult{Valid: true, ResolvedPath: "/usr/local/bin/uv", Version: "0.13.14"})
		case r.URL.Path == "/api/v1/toolchain/executable" && r.Method == http.MethodPut:
			_ = json.NewEncoder(w).Encode(ToolchainSaveExecutableResult{Saved: true, Message: "已保存 uv 路径"})
		case strings.HasPrefix(r.URL.Path, "/api/v1/rtk/"):
			_ = json.NewEncoder(w).Encode(RTKStatus{TargetID: "local", Installed: true, Version: "0.9.1"})
		case r.URL.Path == "/api/v1/network/config":
			_ = json.NewEncoder(w).Encode(NetworkConfig{PublicURL: "https://my.astrorder.dev", Port: 30001})
		case r.URL.Path == "/api/v1/auth/session":
			_ = json.NewEncoder(w).Encode(map[string]any{"authenticated": true})
		default:
			http.Error(w, "unhandled: "+r.Method+" "+r.URL.String(), http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClientWithHTTP(srv.URL, "m2-token", srv.Client())
	ctx := context.Background()

	if prof, err := c.GetOfficeProfile(ctx); err != nil || prof.DisplayName != "Luwei" {
		t.Fatalf("GetOfficeProfile: %+v err=%v", prof, err)
	}
	if _, err := c.SaveOfficeProfile(ctx, OfficePersonaProfile{DisplayName: "Luwei"}); err != nil {
		t.Fatalf("SaveOfficeProfile: %v", err)
	}
	rt, err := c.GetOfficeRouting(ctx)
	if err != nil || !rt.Enabled {
		t.Fatalf("GetOfficeRouting: %+v err=%v", rt, err)
	}
	if _, err := c.SaveOfficeRouting(ctx, rt); err != nil {
		t.Fatalf("SaveOfficeRouting: %v", err)
	}
	if _, err := c.GetOfficeGovernance(ctx); err != nil {
		t.Fatalf("GetOfficeGovernance: %v", err)
	}
	if _, err := c.SaveOfficeGovernance(ctx, map[string]any{"enabled": true}); err != nil {
		t.Fatalf("SaveOfficeGovernance: %v", err)
	}
	if cfg, err := c.GetAIProviders(ctx); err != nil || cfg.DefaultModel != "gpt-5" {
		t.Fatalf("GetAIProviders: %+v err=%v", cfg, err)
	}
	if _, pub, err := c.UpsertAIProvider(ctx, AIProviderPatch{Name: "OpenAI", Protocol: "openai"}); err != nil || pub == nil || pub.ID != "p-1" {
		t.Fatalf("UpsertAIProvider: pub=%+v err=%v", pub, err)
	}
	if _, err := c.SetDefaultAIProvider(ctx, "p-1", "gpt-5", "high"); err != nil {
		t.Fatalf("SetDefaultAIProvider: %v", err)
	}
	if _, err := c.SetEmbeddingAIProvider(ctx, "p-1", "text-embedding-3"); err != nil {
		t.Fatalf("SetEmbeddingAIProvider: %v", err)
	}
	if models, err := c.FetchAIProviderModels(ctx, map[string]any{"id": "p-1"}); err != nil || len(models) != 2 {
		t.Fatalf("FetchAIProviderModels: %+v err=%v", models, err)
	}
	if _, err := c.TestAIProvider(ctx, map[string]any{"id": "p-1"}); err != nil {
		t.Fatalf("TestAIProvider: %v", err)
	}
	if _, err := c.DeleteAIProvider(ctx, "p-1"); err != nil {
		t.Fatalf("DeleteAIProvider: %v", err)
	}
	hl, err := c.GetHelperLLMConfig(ctx)
	if err != nil || !hl.Configured {
		t.Fatalf("GetHelperLLMConfig: %+v err=%v", hl, err)
	}
	if _, err := c.SaveHelperLLMConfig(ctx, hl); err != nil {
		t.Fatalf("SaveHelperLLMConfig: %v", err)
	}
	if _, err := c.TestHelperLLM(ctx, hl); err != nil {
		t.Fatalf("TestHelperLLM: %v", err)
	}
	if _, err := c.GetKernelsStatus(ctx); err != nil {
		t.Fatalf("GetKernelsStatus: %v", err)
	}
	if _, err := c.StartKernelOperation(ctx, "app", "restart", true); err != nil {
		t.Fatalf("StartKernelOperation: %v", err)
	}
	if _, err := c.GetKernelOperation(ctx, "op-1"); err != nil {
		t.Fatalf("GetKernelOperation: %v", err)
	}
	if _, err := c.GetBrowserEngineConfig(ctx); err != nil {
		t.Fatalf("GetBrowserEngineConfig: %v", err)
	}
	if _, err := c.SaveBrowserEngineConfig(ctx, map[string]any{}); err != nil {
		t.Fatalf("SaveBrowserEngineConfig: %v", err)
	}
	if _, err := c.GetCodexDesktopStatus(ctx); err != nil {
		t.Fatalf("GetCodexDesktopStatus: %v", err)
	}
	if secs, err := c.ListSecrets(ctx); err != nil || len(secs.Items) != 1 {
		t.Fatalf("ListSecrets: %+v err=%v", secs, err)
	}
	if sec, err := c.GetSecret(ctx, "sec-1"); err != nil || sec.Slug != "gh" {
		t.Fatalf("GetSecret: %+v err=%v", sec, err)
	}
	if sec, err := c.CreateSecret(ctx, CreateSecretRequest{Name: "WeChat"}); err != nil || sec.ID != "sec-2" {
		t.Fatalf("CreateSecret: %+v err=%v", sec, err)
	}
	if _, err := c.UpdateSecret(ctx, "sec-1", UpdateSecretRequest{}); err != nil {
		t.Fatalf("UpdateSecret: %v", err)
	}
	if _, err := c.TestSecret(ctx, "sec-1"); err != nil {
		t.Fatalf("TestSecret: %v", err)
	}
	if aud, err := c.ListSecretAudit(ctx, 10, "sec-1"); err != nil || len(aud) != 1 {
		t.Fatalf("ListSecretAudit: %+v err=%v", aud, err)
	}
	if err := c.DeleteSecret(ctx, "sec-1"); err != nil {
		t.Fatalf("DeleteSecret: %v", err)
	}
	rc, err := c.GetBrowserRedactionConfig(ctx)
	if err != nil || !rc.Enabled {
		t.Fatalf("GetBrowserRedactionConfig: %+v err=%v", rc, err)
	}
	if _, err := c.SaveBrowserRedactionConfig(ctx, rc); err != nil {
		t.Fatalf("SaveBrowserRedactionConfig: %v", err)
	}
	if _, err := c.GetBrowserRedactionStats(ctx); err != nil {
		t.Fatalf("GetBrowserRedactionStats: %v", err)
	}
	if tr, err := c.TestBrowserRedaction(ctx, "a@b.com", "oa.local", nil); err != nil || tr.HitCount != 1 || tr.Redacted != "[EMAIL]" {
		t.Fatalf("TestBrowserRedaction: %+v err=%v", tr, err)
	}
	if evs, err := c.ListBrowserRedactionEvents(ctx, 5); err != nil || len(evs) != 1 {
		t.Fatalf("ListBrowserRedactionEvents: %+v err=%v", evs, err)
	}
	if err := c.ClearBrowserRedactionEvents(ctx); err != nil {
		t.Fatalf("ClearBrowserRedactionEvents: %v", err)
	}
	if ints, err := c.ListIntegrations(ctx); err != nil || len(ints) != 1 {
		t.Fatalf("ListIntegrations: %+v err=%v", ints, err)
	}
	if _, err := c.CreateIntegration(ctx, IntegrationItem{Name: "Jira", URL: "https://jira.local"}); err != nil {
		t.Fatalf("CreateIntegration: %v", err)
	}
	if _, err := c.UpdateIntegration(ctx, "int-1", IntegrationItem{Name: "Linear App"}); err != nil {
		t.Fatalf("UpdateIntegration: %v", err)
	}
	if err := c.DeleteIntegration(ctx, "int-1"); err != nil {
		t.Fatalf("DeleteIntegration: %v", err)
	}
	if _, err := c.FetchIntegrationMeta(ctx, "https://linear.app"); err != nil {
		t.Fatalf("FetchIntegrationMeta: %v", err)
	}
	specs, err := c.GetShortcutBindings(ctx)
	if err != nil || len(specs) == 0 {
		t.Fatalf("GetShortcutBindings: %+v err=%v", specs, err)
	}
	foundOverride := false
	for _, s := range specs {
		if s.ID == "settings" && s.Binding == "Ctrl+Shift+," {
			foundOverride = true
		}
	}
	if !foundOverride {
		t.Fatalf("expected persisted settings shortcut override in %+v", specs)
	}
	if err := c.SaveShortcutBindings(ctx, map[string]string{"settings": "Ctrl+,"}); err != nil {
		t.Fatalf("SaveShortcutBindings: %v", err)
	}
	if exts, err := c.ListExtensions(ctx); err != nil || len(exts) != 1 {
		t.Fatalf("ListExtensions: %+v err=%v", exts, err)
	}
	// Verify HTTP 409 permission-grant prompt preserves pending_permissions.
	res409, err := c.SetExtensionEnabled(ctx, "im-bridge", true, nil)
	if err != nil || !res409.RequiresPermissionGrant || len(res409.PendingPermissions) != 2 {
		t.Fatalf("SetExtensionEnabled(409): %+v err=%v", res409, err)
	}
	resOK, err := c.SetExtensionEnabled(ctx, "im-bridge", true, res409.PendingPermissions)
	if err != nil || resOK.RequiresPermissionGrant || resOK.Item == nil || !resOK.Item.Enabled {
		t.Fatalf("SetExtensionEnabled(granted): %+v err=%v", resOK, err)
	}
	if _, err := c.RestartExtension(ctx, "im-bridge"); err != nil {
		t.Fatalf("RestartExtension: %v", err)
	}
	if _, err := c.ReloadExtensions(ctx); err != nil {
		t.Fatalf("ReloadExtensions: %v", err)
	}
	if err := c.UninstallExtension(ctx, "ext-1"); err != nil {
		t.Fatalf("UninstallExtension: %v", err)
	}
	if _, err := c.InstallExtensionFromPath(ctx, "/tmp/ext"); err != nil {
		t.Fatalf("InstallExtensionFromPath: %v", err)
	}
	if ec, err := c.GetExtensionConfig(ctx, "im-bridge"); err != nil || ec.PluginID != "im-bridge" {
		t.Fatalf("GetExtensionConfig: %+v err=%v", ec, err)
	}
	if _, err := c.UpdateExtensionConfig(ctx, "im-bridge", map[string]any{"port": 8081}, nil); err != nil {
		t.Fatalf("UpdateExtensionConfig: %v", err)
	}
	if mp, err := c.GetExtensionMarketplace(ctx); err != nil || len(mp) != 1 {
		t.Fatalf("GetExtensionMarketplace: %+v err=%v", mp, err)
	}
	if perf, err := c.GetClientPerfSummary(ctx, 20); err != nil || perf.ClientCount != 2 {
		t.Fatalf("GetClientPerfSummary: %+v err=%v", perf, err)
	}
	if err := c.SubmitClientPerf(ctx, map[string]any{"fps": 60}); err != nil {
		t.Fatalf("SubmitClientPerf: %v", err)
	}
	if err := c.ResetClientPerf(ctx); err != nil {
		t.Fatalf("ResetClientPerf: %v", err)
	}
	if _, err := c.GetClientPerfDashboard(ctx); err != nil {
		t.Fatalf("GetClientPerfDashboard: %v", err)
	}
	if upd, err := c.GetUpdateStatus(ctx); err != nil || !upd.UpdateAvailable {
		t.Fatalf("GetUpdateStatus: %+v err=%v", upd, err)
	}
	if _, err := c.CheckForUpdates(ctx); err != nil {
		t.Fatalf("CheckForUpdates: %v", err)
	}
	if _, err := c.DownloadUpdate(ctx); err != nil {
		t.Fatalf("DownloadUpdate: %v", err)
	}
	if _, err := c.SaveUpdateConfig(ctx, AppUpdateConfig{AutoCheck: true}); err != nil {
		t.Fatalf("SaveUpdateConfig: %v", err)
	}
	if conns, err := c.GetConnections(ctx); err != nil || len(conns.SSH) != 1 {
		t.Fatalf("GetConnections: %+v err=%v", conns, err)
	}
	if envs, err := c.ListEnvironments(ctx); err != nil || len(envs) != 1 {
		t.Fatalf("ListEnvironments: %+v err=%v", envs, err)
	}
	if _, err := c.DiscoverEnvironment(ctx, "local"); err != nil {
		t.Fatalf("DiscoverEnvironment: %v", err)
	}
	if _, err := c.EnvironmentAgentAction(ctx, "local", "codex", "connect", false); err != nil {
		t.Fatalf("EnvironmentAgentAction: %v", err)
	}
	if _, err := c.SaveSSHConnection(ctx, "ssh-1", map[string]any{"host": "10.0.0.2"}); err != nil {
		t.Fatalf("SaveSSHConnection: %v", err)
	}
	if _, err := c.TestSSHConnection(ctx, "ssh-1", nil); err != nil {
		t.Fatalf("TestSSHConnection: %v", err)
	}
	if _, err := c.ConnectSSHConnection(ctx, "ssh-1"); err != nil {
		t.Fatalf("ConnectSSHConnection: %v", err)
	}
	if _, err := c.DisconnectSSHConnection(ctx, "ssh-1"); err != nil {
		t.Fatalf("DisconnectSSHConnection: %v", err)
	}
	if err := c.DeleteSSHConnection(ctx, "ssh-1"); err != nil {
		t.Fatalf("DeleteSSHConnection: %v", err)
	}
	if tgts, err := c.ListSkillTargets(ctx); err != nil || len(tgts) != 1 {
		t.Fatalf("ListSkillTargets: %+v err=%v", tgts, err)
	}
	if sks, err := c.ListTargetSkills(ctx, "local"); err != nil || len(sks) != 1 {
		t.Fatalf("ListTargetSkills: %+v err=%v", sks, err)
	}
	if _, err := c.SearchSkills(ctx, "go"); err != nil {
		t.Fatalf("SearchSkills: %v", err)
	}
	if _, err := c.InstallSkill(ctx, []string{"local"}, "pkg", "go-test"); err != nil {
		t.Fatalf("InstallSkill: %v", err)
	}
	if _, err := c.RemoveSkill(ctx, "local", "go-test"); err != nil {
		t.Fatalf("RemoveSkill: %v", err)
	}
	if targets, err := c.ListToolchainTargetItems(ctx); err != nil || len(targets) != 1 || targets[0].ID != "local" {
		t.Fatalf("ListToolchainTargetItems: %+v err=%v", targets, err)
	}
	if _, err := c.GetToolchainStatus(ctx, "local"); err != nil {
		t.Fatalf("GetToolchainStatus: %v", err)
	}
	if rep, err := c.GetToolchainReport(ctx, "local", true); err != nil || rep.EnvironmentID != "local" || len(rep.Items) != 1 {
		t.Fatalf("GetToolchainReport: %+v err=%v", rep, err)
	}
	if _, err := c.GetToolchainAgentEngines(ctx); err != nil {
		t.Fatalf("GetToolchainAgentEngines: %v", err)
	}
	if netCfg, err := c.GetToolchainNetwork(ctx); err != nil || netCfg.Default.Mirror != "cn" {
		t.Fatalf("GetToolchainNetwork: %+v err=%v", netCfg, err)
	}
	if _, err := c.SaveToolchainNetwork(ctx, "default", "http://127.0.0.1:7890", "cn"); err != nil {
		t.Fatalf("SaveToolchainNetwork: %v", err)
	}
	if job, err := c.StartToolchainInstallJob(ctx, ToolchainInstallRequest{EnvironmentID: "local", ToolIDs: []string{"uv"}, IncludeDeps: true}); err != nil || job.ID != "job-1" {
		t.Fatalf("StartToolchainInstallJob: %+v err=%v", job, err)
	}
	if jobs, err := c.ListToolchainInstallJobs(ctx); err != nil || len(jobs) != 1 {
		t.Fatalf("ListToolchainInstallJobs: %+v err=%v", jobs, err)
	}
	if job, err := c.GetToolchainInstallJob(ctx, "job-1"); err != nil || job.Status != "completed" {
		t.Fatalf("GetToolchainInstallJob: %+v err=%v", job, err)
	}
	if job, err := c.CancelToolchainInstallJob(ctx, "job-1"); err != nil || job.Status != "cancelled" {
		t.Fatalf("CancelToolchainInstallJob: %+v err=%v", job, err)
	}
	if val, err := c.ValidateToolchainExecutable(ctx, "local", "uv", "/usr/local/bin/uv"); err != nil || !val.Valid {
		t.Fatalf("ValidateToolchainExecutable: %+v err=%v", val, err)
	}
	if saved, err := c.SaveToolchainExecutable(ctx, "local", "uv", "/usr/local/bin/uv"); err != nil || !saved.Saved {
		t.Fatalf("SaveToolchainExecutable: %+v err=%v", saved, err)
	}
	if rtk, err := c.GetRTKStatus(ctx, "local", 7); err != nil || !rtk.Installed {
		t.Fatalf("GetRTKStatus: %+v err=%v", rtk, err)
	}
	if _, err := c.InstallRTK(ctx, "local"); err != nil {
		t.Fatalf("InstallRTK: %v", err)
	}
	if _, err := c.UpgradeRTK(ctx, "local"); err != nil {
		t.Fatalf("UpgradeRTK: %v", err)
	}
	if _, err := c.SetRTKAgentEnabled(ctx, "local", "codex", true); err != nil {
		t.Fatalf("SetRTKAgentEnabled: %v", err)
	}
	if nc, err := c.GetNetworkConfig(ctx); err != nil || nc.Port != 30001 {
		t.Fatalf("GetNetworkConfig: %+v err=%v", nc, err)
	}
	if _, err := c.SaveNetworkConfig(ctx, "https://my.astrorder.dev", []string{"https://my.astrorder.dev"}); err != nil {
		t.Fatalf("SaveNetworkConfig: %v", err)
	}
	if authed, err := c.GetAuthSession(ctx); err != nil || !authed {
		t.Fatalf("GetAuthSession: %v err=%v", authed, err)
	}
}

func TestM2CollabRoundtrips(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/bots":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []BotSummary{{ID: "bot-1", Slug: "reviewer", Name: "Reviewer"}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/bots/bot-1":
			_ = json.NewEncoder(w).Encode(BotSummary{ID: "bot-1", Slug: "reviewer", Name: "Reviewer"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/bots":
			_ = json.NewEncoder(w).Encode(BotSummary{ID: "bot-2", Slug: "ops", Name: "Ops"})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/bots/bot-1":
			_ = json.NewEncoder(w).Encode(BotSummary{ID: "bot-1", Name: "Reviewer v2"})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/bots/bot-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/bots/bot-1/docs":
			_ = json.NewEncoder(w).Encode(BotDocsResponse{AgentsMD: "# Reviewer"})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/bots/bot-1/agents-md":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/bots/bot-1/invoke":
			_ = json.NewEncoder(w).Encode(map[string]any{"session_id": "s-bot"})
		case r.Method == http.MethodGet && (r.URL.Path == "/api/v1/bots/shares" || r.URL.Path == "/api/v1/bots/bot-1/shares"):
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []BotShareBrief{{ID: "sh-1", PublicURL: "https://share.local/sh-1"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/bots/bot-1/shares":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "sh-2"})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/bots/bot-1/shares/sh-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/bots/tailcat/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"installed": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/bot-groups":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []BotGroup{{ID: "grp-1", Name: "Design Council"}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/bot-groups/grp-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"group": BotGroup{ID: "grp-1", Name: "Design Council"}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/bot-groups":
			_ = json.NewEncoder(w).Encode(map[string]any{"group": BotGroup{ID: "grp-2", Name: "Launch"}})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/bot-groups/grp-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"group": BotGroup{ID: "grp-1", Name: "Council v2"}})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/bot-groups/grp-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/bot-groups/grp-1/messages":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []BotGroupMessage{{ID: "gm-1", Text: "Ready"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/bot-groups/grp-1/messages":
			_ = json.NewEncoder(w).Encode(map[string]any{"message": BotGroupMessage{ID: "gm-2", Text: "Go"}})
		case r.Method == http.MethodPost && (r.URL.Path == "/api/v1/bot-groups/grp-1/stop" || r.URL.Path == "/api/v1/bot-groups/grp-1/retry"):
			_ = json.NewEncoder(w).Encode(map[string]any{"group": BotGroup{ID: "grp-1", Name: "Design Council"}})
		case r.URL.Path == "/api/v1/ext/im-bridge/overview" ||
			r.URL.Path == "/api/v1/ext/im-bridge/channels/telegram" ||
			r.URL.Path == "/api/v1/ext/im-bridge/channels/telegram/reconnect":
			_ = json.NewEncoder(w).Encode(IMBridgeOverview{
				PluginEnabled: true,
				Channels:      []IMChannelStatus{{Channel: "telegram", State: "connected"}},
			})
		case r.URL.Path == "/api/v1/ext/im-bridge/channels/wechat/qr-start" || r.URL.Path == "/api/v1/ext/im-bridge/channels/wechat/qr-status":
			_ = json.NewEncoder(w).Encode(IMQRLoginSession{ID: "qr-1", Status: "waiting"})
		case r.URL.Path == "/api/v1/ext/im-bridge/channels/telegram/test" || r.URL.Path == "/api/v1/ext/im-bridge/send":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/ext/im-bridge/bindings":
			_ = json.NewEncoder(w).Encode(IMChatBinding{Key: "telegram:123", Channel: "telegram", TargetID: "123"})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/ext/im-bridge/bindings/telegram:123":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/share-inbox":
			_ = json.NewEncoder(w).Encode(ShareInboxListResponse{OK: true, PendingCount: 1, Items: []ShareInboxItem{{ID: "si-1", Title: "Clip"}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/share-inbox/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "status": ShareTargetStatus{Platform: "windows", Registered: true}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/share-inbox/si-1/promote-attachments":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "attachments": []Attachment{{ID: "att-1", Name: "doc.pdf"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/share-inbox/si-1/dismiss":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/share-inbox/si-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/secrets":
			_ = json.NewEncoder(w).Encode(SecretsListResponse{
				Items: []SecretView{
					{ID: "sec-wx", Slug: "wechat_mp_main", Name: "WeChat MP", ProviderID: "wechat-mp", Enabled: true},
					{ID: "sec-other", Slug: "other", Name: "Other", ProviderID: "custom"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/secrets/audit":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []SecretAuditRecord{{ID: "au-wx", SecretID: "sec-wx", Allowed: true}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/agent/invoke":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["capability"] != "secrets.http" {
				http.Error(w, "bad capability", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "total_count": 3})
		default:
			http.Error(w, "unhandled: "+r.Method+" "+r.URL.String(), http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClientWithHTTP(srv.URL, "m2-token", srv.Client())
	ctx := context.Background()

	if bots, err := c.ListBots(ctx); err != nil || len(bots) != 1 {
		t.Fatalf("ListBots: %+v err=%v", bots, err)
	}
	if b, err := c.GetBot(ctx, "bot-1"); err != nil || b.Slug != "reviewer" {
		t.Fatalf("GetBot: %+v err=%v", b, err)
	}
	if b, err := c.CreateBot(ctx, CreateBotRequest{Name: "Ops"}); err != nil || b.ID != "bot-2" {
		t.Fatalf("CreateBot: %+v err=%v", b, err)
	}
	if _, err := c.UpdateBot(ctx, "bot-1", map[string]any{"name": "Reviewer v2"}); err != nil {
		t.Fatalf("UpdateBot: %v", err)
	}
	if docs, err := c.GetBotDocs(ctx, "bot-1"); err != nil || docs.AgentsMD != "# Reviewer" {
		t.Fatalf("GetBotDocs: %+v err=%v", docs, err)
	}
	if err := c.SaveBotAgentsMD(ctx, "bot-1", "# Updated"); err != nil {
		t.Fatalf("SaveBotAgentsMD: %v", err)
	}
	if _, err := c.InvokeBot(ctx, "bot-1", InvokeBotRequest{Prompt: "Review"}); err != nil {
		t.Fatalf("InvokeBot: %v", err)
	}
	if shs, err := c.ListBotShares(ctx, "bot-1"); err != nil || len(shs) != 1 {
		t.Fatalf("ListBotShares: %+v err=%v", shs, err)
	}
	if _, err := c.CreateBotShare(ctx, "bot-1", map[string]any{}); err != nil {
		t.Fatalf("CreateBotShare: %v", err)
	}
	if err := c.DeleteBotShare(ctx, "bot-1", "sh-1"); err != nil {
		t.Fatalf("DeleteBotShare: %v", err)
	}
	if _, err := c.GetTailcatStatus(ctx); err != nil {
		t.Fatalf("GetTailcatStatus: %v", err)
	}
	if err := c.DeleteBot(ctx, "bot-1"); err != nil {
		t.Fatalf("DeleteBot: %v", err)
	}

	if grps, err := c.ListBotGroups(ctx); err != nil || len(grps) != 1 {
		t.Fatalf("ListBotGroups: %+v err=%v", grps, err)
	}
	if g, err := c.GetBotGroup(ctx, "grp-1"); err != nil || g.Name != "Design Council" {
		t.Fatalf("GetBotGroup: %+v err=%v", g, err)
	}
	if g, err := c.CreateBotGroup(ctx, "Launch", "", nil, 4); err != nil || g.ID != "grp-2" {
		t.Fatalf("CreateBotGroup: %+v err=%v", g, err)
	}
	if _, err := c.UpdateBotGroup(ctx, "grp-1", map[string]any{"name": "Council v2"}); err != nil {
		t.Fatalf("UpdateBotGroup: %v", err)
	}
	if msgs, err := c.ListGroupMessages(ctx, "grp-1"); err != nil || len(msgs) != 1 {
		t.Fatalf("ListGroupMessages: %+v err=%v", msgs, err)
	}
	if m, err := c.SendGroupMessage(ctx, "grp-1", SendGroupMessageRequest{Text: "Go"}); err != nil || m.ID != "gm-2" {
		t.Fatalf("SendGroupMessage: %+v err=%v", m, err)
	}
	if _, err := c.StopBotGroup(ctx, "grp-1"); err != nil {
		t.Fatalf("StopBotGroup: %v", err)
	}
	if _, err := c.RetryBotGroup(ctx, "grp-1"); err != nil {
		t.Fatalf("RetryBotGroup: %v", err)
	}
	if err := c.DeleteBotGroup(ctx, "grp-1"); err != nil {
		t.Fatalf("DeleteBotGroup: %v", err)
	}

	if ov, err := c.GetIMBridgeOverview(ctx); err != nil || !ov.PluginEnabled {
		t.Fatalf("GetIMBridgeOverview: %+v err=%v", ov, err)
	}
	if qr, err := c.StartIMBridgeWeChatQR(ctx, ""); err != nil || qr.ID != "qr-1" {
		t.Fatalf("StartIMBridgeWeChatQR: %+v err=%v", qr, err)
	}
	if _, err := c.GetIMBridgeWeChatQRStatus(ctx); err != nil {
		t.Fatalf("GetIMBridgeWeChatQRStatus: %v", err)
	}
	if _, err := c.UpdateIMBridgeChannelConfig(ctx, "telegram", map[string]any{"enabled": true}); err != nil {
		t.Fatalf("UpdateIMBridgeChannelConfig: %v", err)
	}
	if _, err := c.TestIMBridgeChannel(ctx, "telegram"); err != nil {
		t.Fatalf("TestIMBridgeChannel: %v", err)
	}
	if _, err := c.ReconnectIMBridgeChannel(ctx, "telegram"); err != nil {
		t.Fatalf("ReconnectIMBridgeChannel: %v", err)
	}
	if _, err := c.SendIMBridgeMessage(ctx, IMSendRequest{Channel: "telegram", Text: "hi"}); err != nil {
		t.Fatalf("SendIMBridgeMessage: %v", err)
	}
	if b, err := c.UpsertIMBridgeBinding(ctx, "telegram", "123", "bot-1", ""); err != nil || b.Key != "telegram:123" {
		t.Fatalf("UpsertIMBridgeBinding: %+v err=%v", b, err)
	}
	if err := c.DeleteIMBridgeBinding(ctx, "telegram:123"); err != nil {
		t.Fatalf("DeleteIMBridgeBinding: %v", err)
	}

	if si, err := c.ListShareInbox(ctx, "pending"); err != nil || si.PendingCount != 1 {
		t.Fatalf("ListShareInbox: %+v err=%v", si, err)
	}
	if st, err := c.GetShareInboxStatus(ctx); err != nil || !st.Registered {
		t.Fatalf("GetShareInboxStatus: %+v err=%v", st, err)
	}
	if atts, err := c.PromoteShareInboxAttachments(ctx, "si-1"); err != nil || len(atts) != 1 {
		t.Fatalf("PromoteShareInboxAttachments: %+v err=%v", atts, err)
	}
	if err := c.DismissShareInboxItem(ctx, "si-1"); err != nil {
		t.Fatalf("DismissShareInboxItem: %v", err)
	}
	if err := c.DeleteShareInboxItem(ctx, "si-1"); err != nil {
		t.Fatalf("DeleteShareInboxItem: %v", err)
	}

	wx, err := c.GetWeChatMPStatus(ctx)
	if err != nil || !wx.Configured || len(wx.Secrets) != 1 || len(wx.Audit) != 1 {
		t.Fatalf("GetWeChatMPStatus: %+v err=%v", wx, err)
	}
	if res, err := c.WeChatMPProxyHTTP(ctx, "wechat_mp_main", http.MethodPost, "https://api.weixin.qq.com/cgi-bin/draft/batchget", map[string]any{"offset": 0}); err != nil || res["total_count"] != float64(3) {
		t.Fatalf("WeChatMPProxyHTTP: %+v err=%v", res, err)
	}
}

func TestM2OpsAndOfficialPluginsRoundtrips(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/agent/invoke":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			switch body["capability"] {
			case "swarm.telemetry.get":
				_ = json.NewEncoder(w).Encode(map[string]any{"active_workers": 5})
			case "swarm.sos.list":
				_ = json.NewEncoder(w).Encode(map[string]any{"items": []SwarmSOSItem{{ID: "sos-1", Severity: "high"}}})
			case "swarm.sos.resolve":
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
			default:
				http.Error(w, "unknown cap", http.StatusBadRequest)
			}
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/workspace-watches":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []WorkspaceWatchRule{{ID: "ww-1", Workspace: "/repo", Enabled: true}}})
		case r.URL.Path == "/api/v1/agy-accounts/targets" || r.URL.Path == "/api/v1/agent-accounts/codex/targets":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []AccountTarget{{ID: "local", Name: "Local"}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/agy-accounts":
			_ = json.NewEncoder(w).Encode(AgyAccountState{CurrentAccountID: "acc-1", QuotaSupported: true})
		case r.Method == http.MethodPost && (r.URL.Path == "/api/v1/agy-accounts" || r.URL.Path == "/api/v1/agy-accounts/import"):
			_ = json.NewEncoder(w).Encode(AccountSwitchResult{AccountID: "acc-2", Restarted: true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/agent-accounts/codex":
			if r.URL.Query().Get("account_id") != "" {
				_ = json.NewEncoder(w).Encode(map[string]any{"remaining_pct": 92})
				return
			}
			if r.URL.Query().Get("environment_id") != "" {
				_ = json.NewEncoder(w).Encode(PlatformAccountState{CurrentAccountID: "cx-1", QuotaSupported: true})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []AgyAccount{{ID: "cx-1", Name: "Codex Primary"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/agent-accounts/codex":
			_ = json.NewEncoder(w).Encode(AccountSwitchResult{AccountID: "cx-2", Restarted: false})
		case r.URL.Path == "/api/v1/analytics/config":
			_ = json.NewEncoder(w).Encode(AnalyticsGatewayConfig{GatewayType: "magpie", InferenceURL: "http://lan/v1"})
		case r.URL.Path == "/api/v1/analytics/usage" || r.URL.Path == "/api/v1/analytics/quotas":
			_ = json.NewEncoder(w).Encode(map[string]any{"total_cost": 12.5})
		case r.URL.Path == "/api/v1/model-sync/targets":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []CapabilityTarget{{ID: "local", Name: "Local"}}})
		case r.URL.Path == "/api/v1/digest/collect" || r.URL.Path == "/api/v1/digest/generate":
			_ = json.NewEncoder(w).Encode(map[string]any{"markdown": "# Daily Digest"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/digest/history":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []DigestHistoryRecord{{ID: "dg-1", Title: "Weekly"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/digest/history":
			_ = json.NewEncoder(w).Encode(DigestHistoryRecord{ID: "dg-2", Title: "Daily"})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/digest/history" && r.URL.Query().Get("id") == "dg-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/digest/templates":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []DigestTemplate{{ID: "tpl-1", Name: "Executive"}}})
		case r.URL.Path == "/api/v1/learning/overview":
			_ = json.NewEncoder(w).Encode(LearningOverviewResponse{Stats: LearningOverviewStats{PendingCount: 3}})
		case r.URL.Path == "/api/v1/learning/topics":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []LearningTopic{{ID: "lt-1", Title: "Gio Layout"}}})
		case r.URL.Path == "/api/v1/learning/scans":
			_ = json.NewEncoder(w).Encode(map[string]any{"run": LearningScanRun{ID: "sc-1", Status: "completed"}})
		case r.URL.Path == "/api/v1/learning/topics/lt-1" || r.URL.Path == "/api/v1/learning/topics/lt-1/review":
			_ = json.NewEncoder(w).Encode(map[string]any{"topic": LearningTopic{ID: "lt-1", Status: "mastered"}})
		case r.URL.Path == "/api/v1/learning/topics/lt-1/study":
			_ = json.NewEncoder(w).Encode(map[string]any{"session_key": "agy-1::s-study"})
		case r.URL.Path == "/api/v1/backups/targets":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []BackupTarget{{ID: "bt-1", Name: "SQLite"}}, "default_destination_dir": "/backups"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/backups/jobs":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []BackupJob{{ID: "bj-1", Name: "Nightly"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/backups/jobs":
			_ = json.NewEncoder(w).Encode(BackupJob{ID: "bj-2", Name: "Manual"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/backups/jobs/bj-1/run":
			_ = json.NewEncoder(w).Encode(BackupVersion{ID: "bv-1", JobID: "bj-1"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/backups/jobs/bj-1/versions":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []BackupVersion{{ID: "bv-1", JobID: "bj-1"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/backups/versions/bv-1/restore":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/backups/jobs/bj-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.URL.Path == "/api/v1/ext/bastion-ssh/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"running": true})
		case r.URL.Path == "/api/v1/ext/bastion-ssh/config":
			_ = json.NewEncoder(w).Encode(map[string]any{"config": BastionConfig{Policy: "readonly_auto"}})
		case r.URL.Path == "/api/v1/ext/bastion-ssh/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []BastionSessionSummary{{ID: "bs-1", Host: "prod-1", State: "connected"}}})
		case r.URL.Path == "/api/v1/ext/bastion-ssh/sessions/bs-1/tail":
			_ = json.NewEncoder(w).Encode(map[string]any{"output": "uptime: 10 days"})
		case r.URL.Path == "/api/v1/ext/bastion-ssh/sessions/bs-1/exec":
			_ = json.NewEncoder(w).Encode(BastionExecResult{OK: true, Output: "linux"})
		case r.URL.Path == "/api/v1/ext/bastion-ssh/sessions/bs-1/interrupt" || r.URL.Path == "/api/v1/ext/bastion-ssh/sessions/bs-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.URL.Path == "/api/v1/ext/bastion-ssh/approvals":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []BastionApprovalItem{{ID: "ap-1", Command: "rm -rf /tmp/x"}}})
		case r.URL.Path == "/api/v1/ext/bastion-ssh/approvals/ap-1/decide":
			_ = json.NewEncoder(w).Encode(map[string]any{"approval": BastionApprovalItem{ID: "ap-1", Status: "approved"}})
		case r.URL.Path == "/api/v1/ext/bastion-ssh/audit":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []BastionAuditEntry{{ID: "ba-1", Command: "uptime"}}})
		case r.URL.Path == "/api/v1/ext/colab-compute/overview" || r.URL.Path == "/api/v1/ext/colab-compute/refresh":
			_ = json.NewEncoder(w).Encode(ColabOverview{PluginEnabled: true, Runtimes: []ColabRuntimeInstance{{Endpoint: "ep-1", Accelerator: "A100"}}})
		case r.URL.Path == "/api/v1/ext/colab-compute/jobs":
			_ = json.NewEncoder(w).Encode(ColabComputeJob{ID: "cj-1", State: "queued"})
		case r.URL.Path == "/api/v1/ext/colab-compute/jobs/cj-1/cancel":
			_ = json.NewEncoder(w).Encode(ColabComputeJob{ID: "cj-1", State: "canceled"})
		case r.URL.Path == "/api/v1/ext/colab-compute/runtimes/ep-1/unassign" || r.URL.Path == "/api/v1/ext/colab-compute/runtimes/unassign-all":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.URL.Path == "/api/v1/ext/colab-compute/runtimes/ep-1/probe":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "telemetry": ColabGPUTelemetry{GPUName: "NVIDIA A100"}})
		case r.URL.Path == "/api/v1/gitlab/instances":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []GitLabInstance{{ID: "gl-1", Name: "Corp GitLab"}}})
		case r.URL.Path == "/api/v1/gitlab/pipelines":
			_ = json.NewEncoder(w).Encode(GitLabPipelinesResponse{Pipelines: []GitLabPipelineSummary{{ID: 101, Status: "running"}}})
		case r.URL.Path == "/api/v1/gitlab/pipelines/101":
			_ = json.NewEncoder(w).Encode(GitLabPipelineDetailResponse{Pipeline: GitLabPipelineSummary{ID: 101}, Jobs: []GitLabJobSummary{{ID: 201, Name: "test"}}})
		case r.URL.Path == "/api/v1/gitlab/pipelines/101/retry" || r.URL.Path == "/api/v1/gitlab/pipelines/101/cancel" || r.URL.Path == "/api/v1/gitlab/jobs/201/retry":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.URL.Path == "/api/v1/gitlab/jobs/201/trace":
			_ = json.NewEncoder(w).Encode(GitLabJobTraceResponse{JobID: 201, Trace: "PASS"})
		case r.URL.Path == "/api/v1/ext/web-sentinel/overview":
			_ = json.NewEncoder(w).Encode(WebSentinelOverview{PluginEnabled: true, Stats: WebSentinelStats{TotalEvents: 2}})
		case r.URL.Path == "/api/v1/ext/web-sentinel/events":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []WebSentinelEvent{{ID: "ws-1", Source: "oa"}}})
		case r.URL.Path == "/api/v1/ext/web-sentinel/series":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []WebSentinelTrackedSeries{{Key: "sku-1", CurrentValue: 99.5}}})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/ext/web-sentinel/series/sku-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.URL.Path == "/api/v1/ext/web-sentinel/token/ensure":
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "tok-ws", "preview": "tok-***"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/preflight":
			_ = json.NewEncoder(w).Encode(NoospherePreFlightListResponse{
				OK: true,
				Items: []NoospherePreFlightPack{
					{ID: "oa-1", Source: "oa_sentinel", Title: "Budget OA"},
					{ID: "other-1", Source: "manual", Title: "Other"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/preflight/oa-1/act":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "pack": NoospherePreFlightPack{ID: "oa-1", Status: "approved"}})
		case r.URL.Path == "/api/v1/plugins/dbx-status":
			_ = json.NewEncoder(w).Encode(DBXStatus{Configured: true, Reachable: true, BasePath: "/api/v1/plugins/dbx/"})
		case r.URL.Path == "/api/v1/plugins/dbx-exec/connections":
			_ = json.NewEncoder(w).Encode(map[string]any{"connections": []DBXConnection{{ID: "db-1", Name: "Analytics", DBType: "postgres"}}})
		case r.URL.Path == "/api/v1/plugins/dbx-exec/databases":
			_ = json.NewEncoder(w).Encode(map[string]any{"databases": []string{"main", "analytics"}})
		case r.URL.Path == "/api/v1/plugins/dbx-exec/schemas":
			_ = json.NewEncoder(w).Encode(map[string]any{"schemas": []string{"public"}})
		case r.URL.Path == "/api/v1/plugins/dbx-exec/query":
			_ = json.NewEncoder(w).Encode(DBXQueryResult{OK: true, ConnectionID: "db-1", Results: []DBXStatementResult{{RowCount: 1}}})
		case r.URL.Path == "/api/v1/plugins/dbx-exec/cancel":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.URL.Path == "/api/v1/plugins/dbx-exec/bindings":
			_ = json.NewEncoder(w).Encode(map[string]any{"bindings": []map[string]any{{"project": "astrorder"}}})
		default:
			http.Error(w, "unhandled: "+r.Method+" "+r.URL.String(), http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClientWithHTTP(srv.URL, "m2-token", srv.Client())
	ctx := context.Background()

	if tel, err := c.GetSwarmTelemetry(ctx, ""); err != nil || tel["active_workers"] != float64(5) {
		t.Fatalf("GetSwarmTelemetry: %+v err=%v", tel, err)
	}
	if sos, err := c.ListSwarmSOS(ctx); err != nil || len(sos) != 1 {
		t.Fatalf("ListSwarmSOS: %+v err=%v", sos, err)
	}
	if err := c.ResolveSwarmSOS(ctx, "sos-1", "fixed"); err != nil {
		t.Fatalf("ResolveSwarmSOS: %v", err)
	}
	if ww, err := c.ListWorkspaceWatches(ctx); err != nil || len(ww) != 1 {
		t.Fatalf("ListWorkspaceWatches: %+v err=%v", ww, err)
	}

	if tgts, err := c.ListAgyAccountTargets(ctx); err != nil || len(tgts) != 1 {
		t.Fatalf("ListAgyAccountTargets: %+v err=%v", tgts, err)
	}
	if st, err := c.GetAgyAccountState(ctx, "local", true); err != nil || st.CurrentAccountID != "acc-1" {
		t.Fatalf("GetAgyAccountState: %+v err=%v", st, err)
	}
	if id, err := c.SaveAgyAccount(ctx, "local", "Backup"); err != nil || id != "acc-2" {
		t.Fatalf("SaveAgyAccount: %q err=%v", id, err)
	}
	if id, err := c.ImportAgyAccount(ctx, "Imported", "{}"); err != nil || id != "acc-2" {
		t.Fatalf("ImportAgyAccount: %q err=%v", id, err)
	}
	if sw, err := c.SwitchAgyAccount(ctx, "local", "acc-2", true); err != nil || !sw.Restarted {
		t.Fatalf("SwitchAgyAccount: %+v err=%v", sw, err)
	}
	if err := c.DeleteAgyAccount(ctx, "acc-2"); err != nil {
		t.Fatalf("DeleteAgyAccount: %v", err)
	}
	if pAccs, err := c.ListPlatformAccounts(ctx, "codex"); err != nil || len(pAccs) != 1 {
		t.Fatalf("ListPlatformAccounts: %+v err=%v", pAccs, err)
	}
	if pTgts, err := c.ListPlatformAccountTargets(ctx, "codex"); err != nil || len(pTgts) != 1 {
		t.Fatalf("ListPlatformAccountTargets: %+v err=%v", pTgts, err)
	}
	if pSt, err := c.GetPlatformAccountState(ctx, "codex", "local", false); err != nil || pSt.CurrentAccountID != "cx-1" {
		t.Fatalf("GetPlatformAccountState: %+v err=%v", pSt, err)
	}
	if q, err := c.GetPlatformAccountQuota(ctx, "codex", "local", "cx-1", true); err != nil || q["remaining_pct"] != float64(92) {
		t.Fatalf("GetPlatformAccountQuota: %+v err=%v", q, err)
	}
	if sw, err := c.SwitchPlatformAccount(ctx, "codex", "local", "cx-2", false); err != nil || sw.AccountID != "cx-2" {
		t.Fatalf("SwitchPlatformAccount: %+v err=%v", sw, err)
	}

	if ac, err := c.GetAnalyticsConfig(ctx); err != nil || ac.GatewayType != "magpie" {
		t.Fatalf("GetAnalyticsConfig: %+v err=%v", ac, err)
	}
	if _, err := c.UpdateAnalyticsConfig(ctx, map[string]any{"gateway_type": "magpie"}); err != nil {
		t.Fatalf("UpdateAnalyticsConfig: %v", err)
	}
	if u, err := c.GetAnalyticsUsage(ctx, "2026-12-01", "2026-12-28", 7, true); err != nil || u["total_cost"] != 12.5 {
		t.Fatalf("GetAnalyticsUsage: %+v err=%v", u, err)
	}
	if _, err := c.GetAnalyticsQuotas(ctx); err != nil {
		t.Fatalf("GetAnalyticsQuotas: %v", err)
	}
	if mt, err := c.GetModelSyncTargets(ctx); err != nil || len(mt) != 1 {
		t.Fatalf("GetModelSyncTargets: %+v err=%v", mt, err)
	}

	if _, err := c.CollectDigest(ctx, map[string]any{"days": 7}); err != nil {
		t.Fatalf("CollectDigest: %v", err)
	}
	if _, err := c.GenerateDigest(ctx, map[string]any{"template_id": "tpl-1"}); err != nil {
		t.Fatalf("GenerateDigest: %v", err)
	}
	if dh, err := c.ListDigestHistory(ctx); err != nil || len(dh) != 1 {
		t.Fatalf("ListDigestHistory: %+v err=%v", dh, err)
	}
	if dr, err := c.SaveDigestHistory(ctx, DigestHistoryRecord{Title: "Daily"}); err != nil || dr.ID != "dg-2" {
		t.Fatalf("SaveDigestHistory: %+v err=%v", dr, err)
	}
	if err := c.DeleteDigestHistory(ctx, "dg-1"); err != nil {
		t.Fatalf("DeleteDigestHistory: %v", err)
	}
	if dt, err := c.ListDigestTemplates(ctx); err != nil || len(dt) != 1 {
		t.Fatalf("ListDigestTemplates: %+v err=%v", dt, err)
	}

	if lo, err := c.GetLearningOverview(ctx); err != nil || lo.Stats.PendingCount != 3 {
		t.Fatalf("GetLearningOverview: %+v err=%v", lo, err)
	}
	if lts, err := c.ListLearningTopics(ctx, "open", "blackbox_code"); err != nil || len(lts) != 1 {
		t.Fatalf("ListLearningTopics: %+v err=%v", lts, err)
	}
	if sc, err := c.TriggerLearningScan(ctx, 7, ""); err != nil || sc.ID != "sc-1" {
		t.Fatalf("TriggerLearningScan: %+v err=%v", sc, err)
	}
	if lt, err := c.UpdateLearningTopic(ctx, "lt-1", map[string]any{"status": "mastered"}); err != nil || lt.Status != "mastered" {
		t.Fatalf("UpdateLearningTopic: %+v err=%v", lt, err)
	}
	if _, err := c.StartLearningStudy(ctx, "lt-1", "quick", ""); err != nil {
		t.Fatalf("StartLearningStudy: %v", err)
	}
	if lt, err := c.SubmitLearningReview(ctx, "lt-1", "pass", "solid"); err != nil || lt.Status != "mastered" {
		t.Fatalf("SubmitLearningReview: %+v err=%v", lt, err)
	}

	if bts, dir, err := c.ListBackupTargets(ctx); err != nil || len(bts) != 1 || dir != "/backups" {
		t.Fatalf("ListBackupTargets: %+v dir=%q err=%v", bts, dir, err)
	}
	if bjs, err := c.ListBackupJobs(ctx); err != nil || len(bjs) != 1 {
		t.Fatalf("ListBackupJobs: %+v err=%v", bjs, err)
	}
	if bj, err := c.CreateBackupJob(ctx, map[string]any{"name": "Manual"}); err != nil || bj.ID != "bj-2" {
		t.Fatalf("CreateBackupJob: %+v err=%v", bj, err)
	}
	if bv, err := c.RunBackupJob(ctx, "bj-1", "now"); err != nil || bv.ID != "bv-1" {
		t.Fatalf("RunBackupJob: %+v err=%v", bv, err)
	}
	if bvs, err := c.ListBackupVersions(ctx, "bj-1"); err != nil || len(bvs) != 1 {
		t.Fatalf("ListBackupVersions: %+v err=%v", bvs, err)
	}
	if _, err := c.RestoreBackupVersion(ctx, "bv-1", map[string]any{}); err != nil {
		t.Fatalf("RestoreBackupVersion: %v", err)
	}
	if err := c.DeleteBackupJob(ctx, "bj-1", true); err != nil {
		t.Fatalf("DeleteBackupJob: %v", err)
	}

	if _, err := c.GetBastionStatus(ctx); err != nil {
		t.Fatalf("GetBastionStatus: %v", err)
	}
	if bc, err := c.UpdateBastionConfig(ctx, BastionConfig{Policy: "readonly_auto"}); err != nil || bc.Policy != "readonly_auto" {
		t.Fatalf("UpdateBastionConfig: %+v err=%v", bc, err)
	}
	if bs, err := c.ListBastionSessions(ctx); err != nil || len(bs) != 1 {
		t.Fatalf("ListBastionSessions: %+v err=%v", bs, err)
	}
	if tail, err := c.GetBastionSessionTail(ctx, "bs-1", 50); err != nil || tail != "uptime: 10 days" {
		t.Fatalf("GetBastionSessionTail: %q err=%v", tail, err)
	}
	if ex, err := c.ExecBastionCommand(ctx, "bs-1", BastionExecRequest{Command: "uname"}); err != nil || ex.Output != "linux" {
		t.Fatalf("ExecBastionCommand: %+v err=%v", ex, err)
	}
	if err := c.InterruptBastionSession(ctx, "bs-1"); err != nil {
		t.Fatalf("InterruptBastionSession: %v", err)
	}
	if err := c.CloseBastionSession(ctx, "bs-1"); err != nil {
		t.Fatalf("CloseBastionSession: %v", err)
	}
	if aps, err := c.ListBastionApprovals(ctx); err != nil || len(aps) != 1 {
		t.Fatalf("ListBastionApprovals: %+v err=%v", aps, err)
	}
	if ap, err := c.DecideBastionApproval(ctx, "ap-1", true); err != nil || ap.Status != "approved" {
		t.Fatalf("DecideBastionApproval: %+v err=%v", ap, err)
	}
	if aud, err := c.ListBastionAudit(ctx); err != nil || len(aud) != 1 {
		t.Fatalf("ListBastionAudit: %+v err=%v", aud, err)
	}

	if cov, err := c.GetColabOverview(ctx, true); err != nil || len(cov.Runtimes) != 1 {
		t.Fatalf("GetColabOverview: %+v err=%v", cov, err)
	}
	if _, err := c.RefreshColab(ctx); err != nil {
		t.Fatalf("RefreshColab: %v", err)
	}
	if cj, err := c.CreateColabJob(ctx, map[string]any{"command": "python train.py"}); err != nil || cj.ID != "cj-1" {
		t.Fatalf("CreateColabJob: %+v err=%v", cj, err)
	}
	if cj, err := c.CancelColabJob(ctx, "cj-1", true); err != nil || cj.State != "canceled" {
		t.Fatalf("CancelColabJob: %+v err=%v", cj, err)
	}
	if err := c.UnassignColabRuntime(ctx, "ep-1"); err != nil {
		t.Fatalf("UnassignColabRuntime: %v", err)
	}
	if _, err := c.UnassignAllColabRuntimes(ctx); err != nil {
		t.Fatalf("UnassignAllColabRuntimes: %v", err)
	}
	if gpu, err := c.ProbeColabRuntime(ctx, "ep-1"); err != nil || gpu.GPUName != "NVIDIA A100" {
		t.Fatalf("ProbeColabRuntime: %+v err=%v", gpu, err)
	}

	if insts, err := c.ListGitLabInstances(ctx); err != nil || len(insts) != 1 {
		t.Fatalf("ListGitLabInstances: %+v err=%v", insts, err)
	}
	glp := GitLabQueryParams{InstanceID: "gl-1", ProjectPath: "org/app"}
	if pips, err := c.ListGitLabPipelines(ctx, glp); err != nil || len(pips.Pipelines) != 1 {
		t.Fatalf("ListGitLabPipelines: %+v err=%v", pips, err)
	}
	if det, err := c.GetGitLabPipelineDetail(ctx, 101, glp); err != nil || len(det.Jobs) != 1 {
		t.Fatalf("GetGitLabPipelineDetail: %+v err=%v", det, err)
	}
	if _, err := c.RetryGitLabPipeline(ctx, 101, glp); err != nil {
		t.Fatalf("RetryGitLabPipeline: %v", err)
	}
	if _, err := c.CancelGitLabPipeline(ctx, 101, glp); err != nil {
		t.Fatalf("CancelGitLabPipeline: %v", err)
	}
	if tr, err := c.GetGitLabJobTrace(ctx, 201, 200, glp); err != nil || tr.Trace != "PASS" {
		t.Fatalf("GetGitLabJobTrace: %+v err=%v", tr, err)
	}
	if _, err := c.RetryGitLabJob(ctx, 201, glp); err != nil {
		t.Fatalf("RetryGitLabJob: %v", err)
	}

	if wsOv, err := c.GetWebSentinelOverview(ctx); err != nil || wsOv.Stats.TotalEvents != 2 {
		t.Fatalf("GetWebSentinelOverview: %+v err=%v", wsOv, err)
	}
	if wsEvs, err := c.ListWebSentinelEvents(ctx, 10); err != nil || len(wsEvs) != 1 {
		t.Fatalf("ListWebSentinelEvents: %+v err=%v", wsEvs, err)
	}
	if err := c.ClearWebSentinelEvents(ctx); err != nil {
		t.Fatalf("ClearWebSentinelEvents: %v", err)
	}
	if series, err := c.ListWebSentinelSeries(ctx); err != nil || len(series) != 1 {
		t.Fatalf("ListWebSentinelSeries: %+v err=%v", series, err)
	}
	if err := c.DeleteWebSentinelSeries(ctx, "sku-1"); err != nil {
		t.Fatalf("DeleteWebSentinelSeries: %v", err)
	}
	if tok, su, err := c.EnsureWebSentinelToken(ctx); err != nil || tok != "tok-ws" || su == "" {
		t.Fatalf("EnsureWebSentinelToken: tok=%q su=%q err=%v", tok, su, err)
	}
	if got := c.WebSentinelExtensionZipURL(); got != srv.URL+"/api/v1/ext/web-sentinel/extension.zip" {
		t.Fatalf("WebSentinelExtensionZipURL = %q", got)
	}
	if oas, err := c.ListWebSentinelPendingOA(ctx, 10); err != nil || len(oas) != 1 || oas[0].ID != "oa-1" {
		t.Fatalf("ListWebSentinelPendingOA: %+v err=%v", oas, err)
	}
	if oa, err := c.ActOnWebSentinelOA(ctx, "oa-1", "approve", "", "", "LGTM"); err != nil || oa.Status != "approved" {
		t.Fatalf("ActOnWebSentinelOA: %+v err=%v", oa, err)
	}

	if dbx, err := c.GetDBXStatus(ctx); err != nil || !dbx.Reachable {
		t.Fatalf("GetDBXStatus: %+v err=%v", dbx, err)
	}
	if got := c.DBXViewerURL(); got != srv.URL+"/api/v1/plugins/dbx/" {
		t.Fatalf("DBXViewerURL = %q", got)
	}
	if conns, err := c.ListDBXConnections(ctx); err != nil || len(conns) != 1 {
		t.Fatalf("ListDBXConnections: %+v err=%v", conns, err)
	}
	if dbs, err := c.ListDBXDatabases(ctx, "db-1"); err != nil || len(dbs) != 2 {
		t.Fatalf("ListDBXDatabases: %+v err=%v", dbs, err)
	}
	if schs, err := c.ListDBXSchemas(ctx, "db-1", "main"); err != nil || len(schs) != 1 {
		t.Fatalf("ListDBXSchemas: %+v err=%v", schs, err)
	}
	if qr, err := c.ExecDBXQuery(ctx, DBXQueryRequest{ConnectionID: "db-1", SQL: "SELECT 1"}); err != nil || !qr.OK || len(qr.Results) != 1 {
		t.Fatalf("ExecDBXQuery: %+v err=%v", qr, err)
	}
	if err := c.CancelDBXQuery(ctx, "q-1"); err != nil {
		t.Fatalf("CancelDBXQuery: %v", err)
	}
	if bnds, err := c.ListDBXBindings(ctx); err != nil || len(bnds) != 1 {
		t.Fatalf("ListDBXBindings: %+v err=%v", bnds, err)
	}
}

func TestConnectionsSnapshotUnmarshalServerObjectAndNestedSettings(t *testing.T) {
	// 1. Real app-server-go shape: ssh is an object {items: [...]} with nested settings.
	serverJSON := `{
		"local": {"kind": "hermes", "state": "error", "detail": "Session daemon client is unavailable"},
		"ssh": {
			"state": "configured",
			"detail": "SSH 配置已保存",
			"items": [
				{
					"id": "ssh-gpu-1",
					"display_name": "GPU Lab",
					"state": "configured",
					"detail": "ready",
					"settings": {
						"host": "10.0.0.8",
						"port": 2222,
						"user": "ubuntu",
						"identity_file": "/home/me/.ssh/id_ed25519",
						"workspace": "/srv/work"
					}
				}
			]
		}
	}`
	var snap ConnectionsSnapshot
	if err := json.Unmarshal([]byte(serverJSON), &snap); err != nil {
		t.Fatalf("unmarshal server ConnectionsSnapshot failed: %v", err)
	}
	if len(snap.SSH) != 1 {
		t.Fatalf("expected 1 SSH record, got %d", len(snap.SSH))
	}
	rec := snap.SSH[0]
	if rec.ID != "ssh-gpu-1" || rec.DisplayName != "GPU Lab" || rec.Host != "10.0.0.8" || rec.Port != 2222 || rec.User != "ubuntu" || rec.KeyPath != "/home/me/.ssh/id_ed25519" || rec.Workspace != "/srv/work" {
		t.Fatalf("nested settings were not unpacked cleanly: %+v", rec)
	}

	// 2. Flat array shape (backwards compatible with legacy mocks).
	flatJSON := `{"ssh": [{"id": "ssh-2", "host": "10.0.0.9", "port": 22, "key_path": "/k"}]}`
	var flat ConnectionsSnapshot
	if err := json.Unmarshal([]byte(flatJSON), &flat); err != nil {
		t.Fatalf("unmarshal flat ConnectionsSnapshot failed: %v", err)
	}
	if len(flat.SSH) != 1 || flat.SSH[0].Host != "10.0.0.9" || flat.SSH[0].KeyPath != "/k" {
		t.Fatalf("unexpected flat SSH record: %+v", flat.SSH)
	}
}

func TestWave3CollabOpsContractFixes(t *testing.T) {
	var (
		gotSOSInput        map[string]any
		gotGitLabQuery     url.Values
		gotAgyManual       string
		gotIMSettings      IMBridgeSettings
		gotIMSend          IMSendRequest
		gotRestoreConfirm  string
		gotPreflightStatus string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/bots":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"bot": BotSummary{ID: "bot-real-1", Slug: "ops", Name: "Ops Bot", OfficeMode: true},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/bots/bot-real-1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"bot": BotSummary{ID: "bot-real-1", Slug: "ops", Name: "Ops Bot"},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/bots/bot-real-1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"bot": BotSummary{ID: "bot-real-1", Slug: "ops", Name: "Ops Bot Updated", Description: "", OfficeMode: false},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/bots/bot-real-1/jobs/job-1/deliverables":
			if r.URL.Query().Get("session_id") != "sess-9" || r.URL.Query().Get("agent_id") != "codex" {
				http.Error(w, "missing query", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(BotJobDeliverablesResponse{
				JobID:     "job-1",
				OutputDir: "/ws/output/job-1",
				Items: []BotDeliverableItem{
					{Name: "report.pdf", Path: "/ws/output/job-1/report.pdf", RelativePath: "output/job-1/report.pdf", Kind: "document", Size: 2048},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/backups/jobs/bj-9/run":
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"version": BackupVersion{ID: "bv-99", JobID: "bj-9", VersionLabel: "v9", Status: "running"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/backups/versions/bv-99/restore":
			_ = json.NewEncoder(w).Encode(BackupRestorePlan{
				VersionID:    "bv-99",
				ConnectionID: "local",
				TargetPath:   "/workspace/data",
				SourceKind:   "dir",
				Confirmation: "sha256-token-xyz",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/backups/versions/bv-99/restore":
			var body struct {
				Confirmation string `json:"confirmation"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotRestoreConfirm = body.Confirmation
			if body.Confirmation != "sha256-token-xyz" {
				http.Error(w, "invalid confirmation", http.StatusConflict)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"file_count": 42, "hook_status": "skipped"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/agent/invoke":
			var body struct {
				Capability string         `json:"capability"`
				Input      map[string]any `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			switch body.Capability {
			case "swarm.sos.list":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []map[string]any{{
						"id":         "sos_abc123",
						"worker_key": "codex::sess-w1",
						"target_key": "agy::sess-q1",
						"reason":     "build blocked by missing secret",
						"context":    "failed on step 3",
						"status":     "active",
						"created_at": "2026-12-01T10:00:00Z",
					}},
				})
			case "swarm.sos.resolve":
				gotSOSInput = body.Input
				if body.Input["sos_id"] != "sos_abc123" || body.Input["resolution"] != "patched secret" {
					http.Error(w, "sos_id is required", http.StatusBadRequest)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
			}
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/gitlab/pipelines":
			gotGitLabQuery = r.URL.Query()
			_ = json.NewEncoder(w).Encode(GitLabPipelinesResponse{Configured: true, Matched: true})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/ext/im-bridge/settings":
			_ = json.NewDecoder(r.Body).Decode(&gotIMSettings)
			_ = json.NewEncoder(w).Encode(gotIMSettings)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ext/im-bridge/send":
			_ = json.NewDecoder(r.Body).Decode(&gotIMSend)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/agy-accounts":
			gotAgyManual = r.URL.Query().Get("manual")
			_ = json.NewEncoder(w).Encode(AgyQuota{Plan: "Ultra"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/preflight":
			gotPreflightStatus = r.URL.Query().Get("status")
			// Return ONLY non-sentinel items to verify ListWebSentinelPendingOA never leaks unrelated PreFlights.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"items": []map[string]any{
					{"id": "pf-manual", "source": "noosphere", "connector_id": "calendar", "title": "Unrelated"},
				},
			})
		default:
			http.Error(w, "unhandled: "+r.Method+" "+r.URL.String(), http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClientWithHTTP(srv.URL, "tok", srv.Client())
	ctx := context.Background()

	// P0-3: Bot CRUD unwrapping {"bot": ...}
	if b, err := c.CreateBot(ctx, CreateBotRequest{Name: "Ops Bot"}); err != nil || b.ID != "bot-real-1" || !b.OfficeMode {
		t.Fatalf("CreateBot wrapped failed: b=%+v err=%v", b, err)
	}
	if b, err := c.GetBot(ctx, "bot-real-1"); err != nil || b.ID != "bot-real-1" || b.Slug != "ops" {
		t.Fatalf("GetBot wrapped failed: b=%+v err=%v", b, err)
	}
	if b, err := c.UpdateBot(ctx, "bot-real-1", map[string]any{"name": "Ops Bot Updated"}); err != nil || b.Name != "Ops Bot Updated" {
		t.Fatalf("UpdateBot wrapped failed: b=%+v err=%v", b, err)
	}
	if deliv, err := c.ListBotJobDeliverables(ctx, "bot-real-1", "job-1", "sess-9", "codex"); err != nil || len(deliv.Items) != 1 || deliv.Items[0].Name != "report.pdf" {
		t.Fatalf("ListBotJobDeliverables failed: %+v err=%v", deliv, err)
	}

	// P0-1 + P0-2: RunBackupJob {"version": ...} + 2-step restore confirmation
	if bv, err := c.RunBackupJob(ctx, "bj-9", "snap"); err != nil || bv.ID != "bv-99" || bv.VersionLabel != "v9" || bv.Status != "running" {
		t.Fatalf("RunBackupJob wrapped failed: bv=%+v err=%v", bv, err)
	}
	plan, err := c.GetBackupRestorePlan(ctx, "bv-99")
	if err != nil || plan.Confirmation != "sha256-token-xyz" || plan.TargetPath != "/workspace/data" {
		t.Fatalf("GetBackupRestorePlan failed: plan=%+v err=%v", plan, err)
	}
	if _, err := c.RestoreBackupVersion(ctx, "bv-99", map[string]any{"confirmation": plan.Confirmation}); err != nil || gotRestoreConfirm != "sha256-token-xyz" {
		t.Fatalf("RestoreBackupVersion failed: confirm=%q err=%v", gotRestoreConfirm, err)
	}

	// P0-4: Swarm SOS real fields + sos_id/resolution payload
	sos, err := c.ListSwarmSOS(ctx)
	if err != nil || len(sos) != 1 || sos[0].WorkerKey != "codex::sess-w1" || sos[0].Reason != "build blocked by missing secret" || sos[0].Context != "failed on step 3" {
		t.Fatalf("ListSwarmSOS real schema failed: %+v err=%v", sos, err)
	}
	if err := c.ResolveSwarmSOS(ctx, "sos_abc123", "patched secret"); err != nil || gotSOSInput["sos_id"] != "sos_abc123" || gotSOSInput["resolution"] != "patched secret" {
		t.Fatalf("ResolveSwarmSOS failed: input=%+v err=%v", gotSOSInput, err)
	}

	// P0-5: GitLab ?project= (never ?project_path=)
	if _, err := c.ListGitLabPipelines(ctx, GitLabQueryParams{ProjectPath: "group/repo"}); err != nil {
		t.Fatalf("ListGitLabPipelines failed: %v", err)
	}
	if gotGitLabQuery.Get("project") != "group/repo" || gotGitLabQuery.Get("project_path") != "" {
		t.Fatalf("expected ?project=group/repo without project_path, got %v", gotGitLabQuery)
	}

	// P0-6 + P1-5: IM Bridge settings PUT + kind/content send
	on := true
	savedSet, err := c.UpdateIMBridgeSettings(ctx, IMBridgeSettings{
		DefaultPushChannel: "wechat",
		AutoForwardImages:  true,
		Notifications:      IMNotificationPolicy{Enabled: &on, ForwardApprovals: true, ForwardFailures: true},
	})
	if err != nil || savedSet.DefaultPushChannel != "wechat" || !gotIMSettings.Notifications.ForwardApprovals {
		t.Fatalf("UpdateIMBridgeSettings failed: saved=%+v got=%+v err=%v", savedSet, gotIMSettings, err)
	}
	if _, err := c.SendIMBridgeMessage(ctx, IMSendRequest{Channel: "wechat", Kind: "qr", Content: "https://example.com"}); err != nil || gotIMSend.Kind != "qr" || gotIMSend.Content != "https://example.com" {
		t.Fatalf("SendIMBridgeMessage QR failed: got=%+v err=%v", gotIMSend, err)
	}

	// P1-9: GetAgyQuotaManual passes manual=1
	if q, err := c.GetAgyQuotaManual(ctx, "local", "acc-2", true, true); err != nil || q.Plan != "Ultra" || gotAgyManual != "1" {
		t.Fatalf("GetAgyQuotaManual failed: q=%+v manual=%q err=%v", q, gotAgyManual, err)
	}

	// P1-12: ListWebSentinelPendingOA never leaks unrelated Noosphere PreFlights
	oas, err := c.ListWebSentinelPendingOA(ctx, 20)
	if err != nil || len(oas) != 0 {
		t.Fatalf("ListWebSentinelPendingOA leaked unrelated items: %+v err=%v", oas, err)
	}
	metas, err := c.ListWebSentinelOAFormMeta(ctx, 20)
	if err != nil || len(metas) != 0 || gotPreflightStatus != "pending" {
		t.Fatalf("ListWebSentinelOAFormMeta failed: metas=%+v status=%q err=%v", metas, gotPreflightStatus, err)
	}
}
