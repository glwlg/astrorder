package concierge

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/noosphere"
	"astrorder.dev/app-server/internal/store"
)

func TestMobileStateSyncAndProactiveNotice(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "concierge_mobile.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	repo := noosphere.NewRepository(st, nil)
	ctx := context.Background()
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("bootstrap noosphere: %v", err)
	}
	pack, _, err := repo.CreatePreFlightPack(ctx, noosphere.CreatePreFlightRequest{
		RealmID:       "realm_work",
		Source:        "oa_sentinel",
		AutonomyLevel: "L3",
		Title:         "OA 外部云盘接口放行",
		Summary:       "申请外发核心数据",
	})
	if err != nil {
		t.Fatalf("create preflight: %v", err)
	}

	h := NewHandler(Options{
		Store:      st,
		Noosphere:  repo,
		Authorizer: allowAllAuth{},
	})
	svc := h.Service()

	// 1. Proactive notice from Noosphere pushes silent briefing without speech
	svc.PushProactiveNotice(ctx, "preflight", pack.Title, pack.Recommendation, "realm_work", &pack)
	snap := svc.Snapshot(ctx)
	if len(snap.Briefings) == 0 || snap.Briefings[0].ShouldSpeak {
		t.Fatalf("expected silent proactive briefing notice, got %+v", snap.Briefings)
	}

	// 2. Mobile listening sync lights up Desktop Avatar
	body, _ := json.Marshal(MobileListeningRequest{Phase: "recording", Text: "催一下专线排期"})
	req := httptest.NewRequest(http.MethodPost, BasePath+"/mobile/listening", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("mobile/listening status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := svc.Snapshot(ctx); got.AvatarState != AvatarStateListening {
		t.Fatalf("expected avatar listening state from mobile sync, got %s", got.AvatarState)
	}

	// 3. Mobile aggregate state returns L3 PreFlight packs + live concierge state in 1 call
	reqState := httptest.NewRequest(http.MethodGet, BasePath+"/mobile/state?realm_id=realm_work", nil)
	recState := httptest.NewRecorder()
	h.ServeHTTP(recState, reqState)
	if recState.Code != http.StatusOK {
		t.Fatalf("mobile/state status=%d body=%s", recState.Code, recState.Body.String())
	}
	var mob MobileStateSnapshot
	if err := json.Unmarshal(recState.Body.Bytes(), &mob); err != nil {
		t.Fatalf("decode mobile state: %v", err)
	}
	if !mob.OK || len(mob.PreFlightPacks) != 1 || mob.PreFlightPacks[0].ID != pack.ID {
		t.Fatalf("expected 1 pending preflight pack in mobile state, got %+v", mob.PreFlightPacks)
	}
}

func TestMobileListeningAutoExpiresWhenStale(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "concierge_ttl.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Date(2026, 12, 7, 22, 0, 0, 0, time.UTC)
	svc := NewService(Options{
		Store: st,
		Now:   func() time.Time { return now },
	})
	defer func() { _ = svc.Close(context.Background()) }()

	ctx := context.Background()
	svc.SetMobileListeningState(ctx, MobileListeningRequest{Phase: "recording", Text: "测试"})
	if got := svc.Snapshot(ctx); got.AvatarState != AvatarStateListening || got.ListeningPhase != "recording" {
		t.Fatalf("expected active listening immediately, got %+v", got)
	}

	// Simulate PWA killed / network dropped for 16s without heartbeat -> Snapshot must NOT stay stuck!
	now = now.Add(16 * time.Second)
	if got := svc.Snapshot(ctx); got.AvatarState != AvatarStateIdle || got.ListeningPhase != "" {
		t.Fatalf("expected stale mobile listening state to auto-expire to idle, got state=%s phase=%q", got.AvatarState, got.ListeningPhase)
	}
}
