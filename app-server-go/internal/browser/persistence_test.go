package browser

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSessionTargetsSurviveRestartEvenWhenWindowNameCleared(t *testing.T) {
	fake := newFakeCDPServer(t)
	defer fake.server.Close()

	// Simulate cross-origin navigation (e.g. creator.douyin.com via browser.cdp Page.navigate)
	// clearing window.name after initial binding.
	var cleared atomic.Bool
	fake.cdpHandlers.Store("Runtime.evaluate", func(_ string, params map[string]any) (any, error) {
		expr, _ := params["expression"].(string)
		if strings.Contains(expr, "window.name=") {
			return map[string]any{"result": map[string]any{"value": nil}}, nil
		}
		if expr == "window.name" {
			if cleared.Load() {
				return map[string]any{"result": map[string]any{"value": ""}}, nil
			}
			return map[string]any{"result": map[string]any{"value": SessionMarker(fixtureSessionKey)}}, nil
		}
		return map[string]any{"result": map[string]any{"value": map[string]any{
			"ready": "complete",
			"url":   "https://creator.douyin.com/creator-micro/content/upload",
			"title": "抖音创作者中心",
		}}}, nil
	})

	st := newEngineStore(t)
	ctx := context.Background()

	// Process #1: create tab via CallCDP (same path used by publisher bot) and clear window.name.
	mgr1 := NewSessionManager(fake.server.URL, true)
	mgr1.SetStore(st)

	page1, created, err := mgr1.SessionPage(ctx, fixtureSessionKey, false, true, "")
	if err != nil || !created || page1.ID == "" {
		t.Fatalf("mgr1 SessionPage failed: page=%+v created=%v err=%v", page1, created, err)
	}
	// Cross-origin page clears window.name.
	cleared.Store(true)

	// Process #2: simulates full astrorder-app restart with empty in-memory maps + same SQLite store.
	mgr2 := NewSessionManager(fake.server.URL, true)
	mgr2.SetStore(st)

	// Without persistence, create=false would fail with "该会话还没有浏览器标签页" because window.name is "".
	recovered, createdAfterRestart, err := mgr2.SessionPage(ctx, fixtureSessionKey, false, false, "")
	if err != nil {
		t.Fatalf("expected persisted target recovery after restart, got error: %v", err)
	}
	if createdAfterRestart {
		t.Fatalf("expected existing tab to be reused, not newly created")
	}
	if recovered.ID != page1.ID {
		t.Fatalf("recovered targetID=%q want %q", recovered.ID, page1.ID)
	}

	// Unrelated session MUST NOT steal or see fixtureSessionKey's persisted tab.
	if _, _, err := mgr2.SessionPage(ctx, "agent-2::other-session", false, false, ""); err == nil {
		t.Fatalf("expected unrelated session with create=false to not see fixtureSessionKey tab")
	}
}

func TestMultiTabActiveSelectionAndCleanupPersistAcrossRestarts(t *testing.T) {
	fake := newFakeCDPServer(t)
	defer fake.server.Close()

	// Always return empty window.name on probe so recovery depends 100% on durable store persistence.
	fake.cdpHandlers.Store("Runtime.evaluate", func(_ string, params map[string]any) (any, error) {
		expr, _ := params["expression"].(string)
		if expr == "window.name" {
			return map[string]any{"result": map[string]any{"value": ""}}, nil
		}
		return map[string]any{"result": map[string]any{"value": map[string]any{
			"ready": "complete",
			"url":   "https://example.com",
			"title": "Example",
		}}}, nil
	})

	st := newEngineStore(t)
	ctx := context.Background()

	// Process #1: open two tabs, then select the first tab as active.
	raw1, err := NewHandler(Options{Store: st, CDPURL: fake.server.URL, NoAutoExec: true})
	if err != nil {
		t.Fatal(err)
	}
	mgr1 := raw1.(*Handler).Manager()

	snapA, err := mgr1.NewTab(ctx, fixtureSessionKey, "about:blank")
	if err != nil {
		t.Fatalf("NewTab A: %v", err)
	}
	snapB, err := mgr1.NewTab(ctx, fixtureSessionKey, "about:blank")
	if err != nil {
		t.Fatalf("NewTab B: %v", err)
	}
	if snapA.TargetID == snapB.TargetID {
		t.Fatalf("expected distinct tab IDs, got %q", snapA.TargetID)
	}
	if _, err := mgr1.SelectTab(ctx, fixtureSessionKey, snapA.TargetID); err != nil {
		t.Fatalf("SelectTab A: %v", err)
	}

	// Process #2: restart -> verify both tabs and active=A survive intact.
	raw2, err := NewHandler(Options{Store: st, CDPURL: fake.server.URL, NoAutoExec: true})
	if err != nil {
		t.Fatal(err)
	}
	mgr2 := raw2.(*Handler).Manager()

	tabsInfo, err := mgr2.ListTabs(ctx, fixtureSessionKey)
	if err != nil {
		t.Fatalf("ListTabs after restart: %v", err)
	}
	if len(tabsInfo.Tabs) != 2 || tabsInfo.ActiveTargetID != snapA.TargetID {
		t.Fatalf("expected 2 tabs with active=%q, got %+v", snapA.TargetID, tabsInfo)
	}

	// Externally close tab B in Edge while server is running -> next recovery prunes B and persists only A.
	fake.pagesMu.Lock()
	var onlyA []PageTarget
	for _, p := range fake.pages {
		if p.ID != snapB.TargetID {
			onlyA = append(onlyA, p)
		}
	}
	fake.pages = onlyA
	fake.pagesMu.Unlock()

	tabsAfterExternalClose, err := mgr2.ListTabs(ctx, fixtureSessionKey)
	if err != nil {
		t.Fatalf("ListTabs after external close: %v", err)
	}
	if len(tabsAfterExternalClose.Tabs) != 1 || tabsAfterExternalClose.ActiveTargetID != snapA.TargetID {
		t.Fatalf("expected only tab A after external close, got %+v", tabsAfterExternalClose)
	}

	// CloseSession removes persisted entry so process #3 starts completely empty.
	if err := mgr2.CloseSession(ctx, fixtureSessionKey); err != nil {
		t.Fatalf("CloseSession: %v", err)
	}
	raw3, err := NewHandler(Options{Store: st, CDPURL: fake.server.URL, NoAutoExec: true})
	if err != nil {
		t.Fatal(err)
	}
	mgr3 := raw3.(*Handler).Manager()
	mgr3.targetMu.Lock()
	remaining := len(mgr3.sessionTargets[fixtureSessionKey])
	mgr3.targetMu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected 0 persisted targets after CloseSession, got %d", remaining)
	}
}
