package sidecar

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/features/plugins_host"
	"astrorder.dev/mygo/internal/state"
)

func TestBuildDBXInjectSQLScriptEscapesArbitrarySQL(t *testing.T) {
	sqlText := "BEGIN ISOLATION LEVEL REPEATABLE READ, READ ONLY;\n-- 含 '单引号' \"双引号\" `反引号`\nSELECT * FROM ops_metadata WHERE note = 'a\\nb';"
	script, err := buildDBXInjectSQLScript(dbxSQLInjectPayload{
		Filename: "query_559831f77d53.sql",
		Content:  sqlText,
		Line:     3,
	})
	if err != nil {
		t.Fatalf("buildDBXInjectSQLScript error: %v", err)
	}
	if strings.HasSuffix(strings.TrimSpace(script), ";") {
		t.Fatalf("expected expression script without trailing semicolon for single-trip Page.EvalContext")
	}
	for _, want := range []string{
		"__vue_app__",
		"$pinia",
		"stores.get('query')",
		"store.createTab(",
		"query_559831f77d53.sql",
		"REPEATABLE READ",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("expected script to contain %q", want)
		}
	}
}

func TestSidecarDBXSQLAutoInjectRetryAndRepeatHandoff(t *testing.T) {
	store := newSeededStore()
	web := bridge.NewWebHost()
	var evalCalls atomic.Int32
	var lastScript atomic.Value

	web.SetEvalJSFn(func(_ context.Context, code string) (any, error) {
		n := evalCalls.Add(1)
		lastScript.Store(code)
		switch n {
		case 1:
			return `{"ready":false,"ok":false,"reason":"store_not_ready"}`, nil
		case 2:
			return `{"ready":false,"ok":false,"reason":"tabs_loading"}`, nil
		default:
			return `{"ready":true,"ok":true,"tabId":"tab-42","reused":false,"connectionBound":true}`, nil
		}
	})

	ph := plugins_host.New(web, nil, store)
	panel := New(store, nil)
	panel.SetPluginHost(ph)
	panel.mu.Lock()
	panel.dbxInjectInterval = 15 * time.Millisecond
	panel.dbxInjectTimeout = 2 * time.Second
	panel.mu.Unlock()
	defer panel.Release()

	// 1. Simulate Chat "在 DBX 打开" writing dbx-sql:<title> + SQL body into Store.
	sqlBody := "SELECT region, COUNT(*) FROM orders GROUP BY region;"
	store.Update(func(st *state.State) {
		st.Sidecar.SelectedFilePath = DBXSQLHandoffPrefix + "query_orders.sql"
		st.Sidecar.SelectedFileContent = sqlBody
	})
	panel.OpenTab(SidecarDBX)

	tt := makePanelTester(t, store, panel, 980, 720)
	waitUntil(t, tt, store, "DBX SQL injected via Pinia bridge", func() bool {
		return tt.HasText("已写入") && evalCalls.Load() >= 3
	})

	if gotScript, _ := lastScript.Load().(string); !strings.Contains(gotScript, "SELECT region, COUNT(*) FROM orders GROUP BY region;") {
		t.Fatalf("expected injected JS to carry SQL payload, got %q", gotScript)
	}
	// Store handoff should have been consumed cleanly so switching tabs won't re-inject stale SQL.
	var selPathAfter string
	store.Read(func(st *state.State) { selPathAfter = st.Sidecar.SelectedFilePath })
	if selPathAfter != "" {
		t.Fatalf("expected store handoff SelectedFilePath consumed after pickup, got %q", selPathAfter)
	}

	// Verify success toast was pushed.
	var hasSuccessToast bool
	store.Read(func(st *state.State) {
		for _, toast := range st.Toasts {
			if strings.Contains(toast.Message, "已将 query_orders.sql 写入右侧 DBX") {
				hasSuccessToast = true
			}
		}
	})
	if !hasSuccessToast {
		t.Fatalf("expected DBX injection success toast in store")
	}

	// 2. Clicking "在 DBX 打开" AGAIN with the exact same SQL block must re-trigger injection!
	beforeRepeat := evalCalls.Load()
	store.Update(func(st *state.State) {
		st.Sidecar.SelectedFilePath = DBXSQLHandoffPrefix + "query_orders.sql"
		st.Sidecar.SelectedFileContent = sqlBody
	})
	waitUntil(t, tt, store, "repeat DBX SQL handoff re-injected", func() bool {
		return evalCalls.Load() > beforeRepeat
	})

	// 3. Clicking the manual "写入 DBX" retry button on the strip also re-triggers injection!
	beforeManual := evalCalls.Load()
	if err := tt.Click("写入 DBX"); err != nil {
		t.Fatalf("click 写入 DBX: %v", err)
	}
	waitUntil(t, tt, store, "manual 写入 DBX button triggers injection", func() bool {
		return evalCalls.Load() > beforeManual
	})
}

func TestSidecarDBXSQLInjectTimeoutShowsFailedStatus(t *testing.T) {
	store := newSeededStore()
	web := bridge.NewWebHost()
	web.SetEvalJSFn(func(_ context.Context, _ string) (any, error) {
		return `{"ready":false,"ok":false,"reason":"store_not_ready"}`, nil
	})
	ph := plugins_host.New(web, nil, store)
	panel := New(store, nil)
	panel.SetPluginHost(ph)
	panel.mu.Lock()
	panel.dbxInjectInterval = 15 * time.Millisecond
	panel.dbxInjectTimeout = 80 * time.Millisecond
	panel.mu.Unlock()
	defer panel.Release()

	panel.OpenDBXWithSQL("locked.sql", "SELECT 1;")
	tt := makePanelTester(t, store, panel, 980, 720)
	waitUntil(t, tt, store, "DBX SQL timeout surfaces 待写入 status", func() bool {
		return tt.HasText("待写入") && tt.HasText("写入 DBX")
	})
}
