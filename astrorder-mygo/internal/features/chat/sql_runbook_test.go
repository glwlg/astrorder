package chat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func TestExtractSQLRunbookStepsPreservesSubdirsAndDocumentOrder(t *testing.T) {
	md := strings.Join([]string{
		"按以下顺序执行迁移与校验：",
		"1. [record-applied.sql](services/slo/migrations/record-applied.sql)",
		"2. [001_slo_core.sql](services/slo/migrations/001_slo_core.sql)",
		"3. [record-applied.sql](services/node/migrations/record-applied.sql)",
		"4. `services/node/migrations/014_verify_nodes.sql`",
		"",
		"```sql",
		"-- 最终核验",
		"SELECT COUNT(*) FROM slo_core;",
		"```",
	}, "\n")

	steps := ExtractSQLRunbookSteps(md, "/repo/opscore")
	if len(steps) != 5 {
		t.Fatalf("expected 5 ordered runbook steps, got %d: %+v", len(steps), steps)
	}
	if steps[0].Label != "record-applied.sql" || steps[0].Subtitle != "services/slo/migrations" {
		t.Fatalf("step 0 mismatch: %+v", steps[0])
	}
	if steps[2].Label != "record-applied.sql" || steps[2].Subtitle != "services/node/migrations" {
		t.Fatalf("step 2 mismatch (same basename in distinct subdir): %+v", steps[2])
	}
	if steps[0].RunKey == steps[2].RunKey {
		t.Fatalf("distinct record-applied.sql files must not collide: %q", steps[0].RunKey)
	}
	if steps[3].RiskHint != "read_only" {
		t.Fatalf("expected 014_verify_nodes.sql heuristic read_only, got %q", steps[3].RiskHint)
	}
	if steps[4].Kind != "snippet" || steps[4].RiskHint != "read_only" || steps[4].Subtitle != "最终核验" {
		t.Fatalf("step 4 inline snippet mismatch: %+v", steps[4])
	}
}

func TestSQLRunbookSerialPipelineConfirmPersistStaleAndFailStop(t *testing.T) {
	ui.TakeTurn(t)
	restorePath := SetSQLFileStatusPathForTest(filepath.Join(t.TempDir(), "sql-status.json"))
	defer restorePath()

	var mu sync.Mutex
	var execOrder []string
	failSecond := false
	fileMtime := int64(1700000001000)

	filesContent := map[string]string{
		"/repo/opscore/services/a/001_init.sql":   "CREATE TABLE demo_a (id INT);",
		"/repo/opscore/services/a/002_verify.sql": "SELECT 1 AS ok;",
		"/repo/opscore/services/b/003_check.sql":  "SELECT 2 AS ok;",
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/plugins/dbx-exec/bindings":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"bindings": []api.DBXProjectBinding{{
					ProjectKey:   "proj-ops",
					WorkspaceKey: "/repo/opscore",
					ProjectLabel: "OpsCore",
					Targets: []api.DBXProjectTarget{
						{ID: "conn-dev::ops_dev", ConnectionID: "conn-dev", ConnectionName: "dev", Database: "ops_dev", Label: "本地开发库"},
						{ID: "conn-prod::ops_prod", ConnectionID: "conn-prod", ConnectionName: "prod", Database: "ops_prod", Label: "生产库", IsProd: true},
					},
				}},
			})
		case "/api/v1/plugins/dbx-exec/connections":
			_ = json.NewEncoder(w).Encode(map[string]any{"connections": []any{}})
		case "/api/v1/files/raw":
			p := r.URL.Query().Get("path")
			if body, ok := filesContent[p]; ok {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				_, _ = w.Write([]byte(body))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case "/api/v1/files/exists":
			var req struct {
				Paths []string `json:"paths"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			mt := fileMtime
			mu.Unlock()
			mtimes := map[string]int64{}
			for _, p := range req.Paths {
				mtimes[p] = mt
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"existing": req.Paths,
				"mtimes":   mtimes,
			})
		case "/api/v1/plugins/dbx-exec/query":
			var req api.DBXExecRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			execOrder = append(execOrder, req.SourceName)
			shouldFail := failSecond && req.SourceName == "002_verify.sql"
			mu.Unlock()
			if shouldFail {
				_ = json.NewEncoder(w).Encode(api.DBXExecResult{
					OK:             false,
					Error:          "relation demo_missing does not exist",
					TotalElapsedMs: 9,
				})
				return
			}
			aff := int64(1)
			_ = json.NewEncoder(w).Encode(api.DBXExecResult{
				OK:             true,
				TotalElapsedMs: 12,
				Classification: ClassifySQL(req.SQL),
				Results: []api.DBXStatementResult{{
					Index:        0,
					SQL:          req.SQL,
					RowCount:     1,
					AffectedRows: &aff,
					ElapsedMs:    12,
				}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	makeView := func() (*state.Store, *View, *ui.Tester) {
		st := state.NewStore()
		st.ApplyBootstrap(api.BootstrapPayload{
			Agents: []api.Agent{{ID: "agy-1", Name: "Antigravity", Kind: "agy", Status: "online"}},
			Projects: []api.Project{{
				ID: "proj-ops", ProjectID: "proj-ops", ProjectName: "OpsCore", Workspace: "/repo/opscore",
			}},
			Sessions: []api.Session{{
				ID: "sess-rb-1", AgentID: "agy-1", ProjectID: "proj-ops",
				Title: "Runbook 测试", Workspace: "/repo/opscore", Status: "idle",
			}},
		})
		st.SetActiveSession("agy-1", "sess-rb-1")
		st.SetPluginEnabled("dbx-viewer", true)
		msg := api.Message{
			ID:        "msg-rb-1",
			Role:      "assistant",
			Kind:      "message",
			CreatedAt: time.Now().Format(time.RFC3339),
			Text: strings.Join([]string{
				"请按序执行：",
				"- [001_init.sql](services/a/001_init.sql)",
				"- [002_verify.sql](services/a/002_verify.sql)",
				"- [003_check.sql](services/b/003_check.sql)",
			}, "\n"),
		}
		st.SetMessages("agy-1", "sess-rb-1", []api.Message{msg}, "")
		cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
		v := New(st, cl, Callbacks{})
		tt := ui.NewTester(func() {
			c := ui.Current()
			v.bindContexts(c)
			p := theme.For(false)
			c.SetTheme(theme.UITheme(false))
			ui.ScrollView().Key("rb-test-scroll").Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.CanvasBg)).Children(func() {
				ui.Column().Style(style.Width(style.Percent(100)), style.Padding(16, 20), style.Gap(10)).Children(func() {
					ui.Dynamic(func() {
						v.linkagesRev.Track()
						_ = v.store.ActiveSessionSig().Get()
						_ = v.store.PluginsSig().Get()
						_ = v.store.MessagesSig().Get()
						snap := v.snapshot()
						parsed := parseAssistantMessageBody(msg, snap.Session)
						v.renderMessageLinkages(p, &snap, msg, parsed)
					})
				})
			})
			v.RenderOverlays()
		}, 1180, 900)
		t.Cleanup(tt.Close)
		return st, v, tt
	}

	st, v, tt := makeView()
	defer resetLinkagesForTest(v)

	waitFor := func(tester *ui.Tester, desc string, pred func() bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			tester.Frame()
			if pred() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s; texts=%v", desc, tester.Texts())
	}

	waitFor(tt, "runbook hydrated with target DB and subdirs", func() bool {
		return tt.HasText("交付执行清单 · 3 步 SQL") && tt.HasText("本地开发库") && tt.HasText("services/a") && tt.HasText("按序串行执行")
	})

	// 1. Click "按序串行执行" -> preflight detects DDL in step 1 and opens centered floating SqlBatchConfirmModal!
	if err := tt.Click("按序串行执行"); err != nil {
		t.Fatalf("click 按序串行执行: %v", err)
	}
	waitFor(tt, "batch confirm modal shown with SQL preview", func() bool {
		return tt.HasText("确认按序执行 SQL 清单（3 步）") &&
			tt.HasText("高危 DDL") &&
			tt.HasText("CREATE") &&
			tt.HasText("demo_a") &&
			tt.HasText("确认按序执行 (3 步)")
	})
	if !v.HasActiveSQLModal() {
		t.Fatal("expected HasActiveSQLModal() == true while batch modal is open")
	}

	// Verify 全部展开 / 全部收起 toggle works inside modal
	if err := tt.Click("全部展开"); err != nil {
		t.Fatalf("click 全部展开: %v", err)
	}
	tt.Frame()
	if !tt.HasText("全部收起") || !tt.HasText("已展开 3 / 3") {
		t.Fatalf("expected all 3 steps expanded; texts=%v", tt.Texts())
	}

	// 2. Confirm -> executes strictly 1 -> 2 -> 3 sequentially and persists!
	if err := tt.Click("确认按序执行 (3 步)"); err != nil {
		t.Fatalf("click 确认按序执行: %v", err)
	}
	waitFor(tt, "all 3 steps succeeded sequentially", func() bool {
		return tt.HasText("已完成 3/3") && tt.HasText("全部已完成")
	})

	mu.Lock()
	gotOrder := append([]string(nil), execOrder...)
	mu.Unlock()
	if strings.Join(gotOrder, ",") != "001_init.sql,002_verify.sql,003_check.sql" {
		t.Fatalf("unexpected serial execution order: %v", gotOrder)
	}

	// 3. Quote summary into composer!
	if err := tt.Click("填入输入框"); err != nil {
		t.Fatalf("click 填入输入框: %v", err)
	}
	tt.Frame()
	var comp string
	st.Read(func(s *state.State) { comp = s.Composer.Input })
	if !strings.Contains(comp, "已完成以下 3 项 SQL 执行") || !strings.Contains(comp, "services/a/001_init.sql") {
		t.Fatalf("unexpected runbook summary in composer: %q", comp)
	}

	// 4. Simulate app restart (new View + reload from persisted JSON) -> STILL shows 已完成 3/3!
	globalSQLFileStatus.mu.Lock()
	globalSQLFileStatus.loaded = false
	globalSQLFileStatus.entries = make(map[string]sqlFileStatusRecord)
	globalSQLFileStatus.observedMtimes = make(map[string]int64)
	globalSQLFileStatus.mu.Unlock()

	_, v2, tt2 := makeView()
	defer resetLinkagesForTest(v2)
	waitFor(tt2, "persisted execution badges restored after restart", func() bool {
		return tt2.HasText("已完成 3/3") && tt2.HasText("已通过")
	})

	// 5. Simulate disk edit (mtime bumps to T2) on fresh probe -> flips to "已更新" & runnable again!
	mu.Lock()
	fileMtime = 1700000099000
	failSecond = true
	execOrder = nil
	mu.Unlock()

	_, v3, tt3 := makeView()
	defer resetLinkagesForTest(v3)
	waitFor(tt3, "stale mtime flips badges to 已更新", func() bool {
		return tt3.HasText("已更新") && tt3.HasText("已完成 0/3") && tt3.HasText("按序串行执行")
	})

	// 6. Fail-stop: step 2 fails -> step 3 MUST halt ("未执行") and NEVER execute!
	if err := tt3.Click("按序串行执行"); err != nil {
		t.Fatalf("click 按序串行执行 (fail-stop): %v", err)
	}
	waitFor(tt3, "batch confirm panel before fail-stop", func() bool {
		return tt3.HasText("确认按序执行 (3 步)")
	})
	if err := tt3.Click("确认按序执行 (3 步)"); err != nil {
		t.Fatalf("click 确认按序执行 (fail-stop): %v", err)
	}
	waitFor(tt3, "step 2 failed and step 3 halted", func() bool {
		return tt3.HasText("失败") && tt3.HasText("未执行") && tt3.HasText("前置步骤失败，已中止后续 1 步")
	})
	mu.Lock()
	haltedOrder := append([]string(nil), execOrder...)
	mu.Unlock()
	if strings.Join(haltedOrder, ",") != "001_init.sql,002_verify.sql" {
		t.Fatalf("expected fail-stop after 002_verify.sql without running 003_check.sql, got %v", haltedOrder)
	}
}

func TestSQLRunbookLazyDetailPreviewAndProdModals(t *testing.T) {
	ui.TakeTurn(t)
	restorePath := SetSQLFileStatusPathForTest(filepath.Join(t.TempDir(), "sql-modal-status.json"))
	defer restorePath()

	var mu sync.Mutex
	var executedNames []string
	filesContent := map[string]string{
		"/repo/opscore/sql/drop_old.sql": "BEGIN;\nDROP TABLE IF EXISTS public.weekly_reports;\nCOMMIT;",
		"/repo/opscore/sql/record.sql":   "INSERT INTO schema_migrations(version) VALUES ('20261229');",
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/plugins/dbx-exec/bindings":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"bindings": []api.DBXProjectBinding{{
					ProjectKey:   "proj-ops",
					WorkspaceKey: "/repo/opscore",
					ProjectLabel: "OpsCore",
					Targets: []api.DBXProjectTarget{
						{ID: "conn-prod::ops_prod", ConnectionID: "conn-prod", ConnectionName: "线上数据库", Database: "ops_prod", Label: "线上数据库", IsProd: true},
						{ID: "conn-dev::ops_dev", ConnectionID: "conn-dev", ConnectionName: "本地开发库", Database: "ops_dev", Label: "本地开发库"},
					},
				}},
			})
		case "/api/v1/plugins/dbx-exec/connections":
			_ = json.NewEncoder(w).Encode(map[string]any{"connections": []any{}})
		case "/api/v1/files/raw":
			p := r.URL.Query().Get("path")
			if body, ok := filesContent[p]; ok {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				_, _ = w.Write([]byte(body))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case "/api/v1/files/exists":
			_ = json.NewEncoder(w).Encode(map[string]any{"existing": []string{}, "mtimes": map[string]int64{}})
		case "/api/v1/plugins/dbx-exec/query":
			var req api.DBXExecRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			executedNames = append(executedNames, req.SourceName)
			mu.Unlock()
			aff := int64(1)
			_ = json.NewEncoder(w).Encode(api.DBXExecResult{
				OK:             true,
				TotalElapsedMs: 8,
				Classification: ClassifySQL(req.SQL),
				Results:        []api.DBXStatementResult{{Index: 0, SQL: req.SQL, AffectedRows: &aff, ElapsedMs: 8}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	st.ApplyBootstrap(api.BootstrapPayload{
		Agents:   []api.Agent{{ID: "agy-1", Name: "Antigravity", Kind: "agy", Status: "online"}},
		Projects: []api.Project{{ID: "proj-ops", ProjectID: "proj-ops", ProjectName: "OpsCore", Workspace: "/repo/opscore"}},
		Sessions: []api.Session{{ID: "sess-prod-1", AgentID: "agy-1", ProjectID: "proj-ops", Title: "PROD Modal 测试", Workspace: "/repo/opscore", Status: "idle"}},
	})
	st.SetActiveSession("agy-1", "sess-prod-1")
	msg := api.Message{
		ID:        "msg-prod-1",
		Role:      "assistant",
		Kind:      "message",
		CreatedAt: time.Now().Format(time.RFC3339),
		Text:      "执行脚本：\n1. [drop_old.sql](sql/drop_old.sql)\n2. [record.sql](sql/record.sql)",
	}
	st.SetMessages("agy-1", "sess-prod-1", []api.Message{msg}, "")
	st.SetPluginEnabled("dbx-viewer", true)

	cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	v := New(st, cl, Callbacks{})
	defer resetLinkagesForTest(v)

	tt := ui.NewTester(func() {
		c := ui.Current()
		v.bindContexts(c)
		p := theme.For(false)
		c.SetTheme(theme.UITheme(false))
		ui.ScrollView().Key("rb-prod-scroll").Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.CanvasBg)).Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Padding(16, 20), style.Gap(10)).Children(func() {
				ui.Dynamic(func() {
					v.linkagesRev.Track()
					_ = v.store.ActiveSessionSig().Get()
					_ = v.store.PluginsSig().Get()
					_ = v.store.MessagesSig().Get()
					snap := v.snapshot()
					parsed := parseAssistantMessageBody(msg, snap.Session)
					v.renderMessageLinkages(p, &snap, msg, parsed)
				})
			})
		})
		v.RenderOverlays()
	}, 1180, 900)
	t.Cleanup(tt.Close)

	waitFor := func(desc string, pred func() bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if pred() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s; texts=%v", desc, tt.Texts())
	}

	waitFor("prod runbook hydrated", func() bool {
		return tt.HasText("交付执行清单 · 2 步 SQL") && tt.HasText("线上数据库 [PROD]") && tt.HasText("详情")
	})

	// 1. Clicking "详情" on step 1 lazily loads & displays full SQL content inside the card!
	if err := tt.Click("详情"); err != nil {
		t.Fatalf("click 详情: %v", err)
	}
	waitFor("lazy step SQL preview rendered", func() bool {
		return tt.HasText("weekly_reports") && tt.HasText("多语句脚本（共 3 条语句）")
	})

	// 2. Clicking "按序串行执行" opens PROD SqlBatchConfirmModal with PROD protection banner & statement counts!
	if err := tt.Click("按序串行执行"); err != nil {
		t.Fatalf("click 按序串行执行: %v", err)
	}
	waitFor("PROD batch modal rendered", func() bool {
		return tt.HasText("确认按序执行 SQL 清单（2 步）") &&
			tt.HasText("生产环境保护：当前目标标记为 PROD") &&
			tt.HasText("确认在 PROD 按序执行 (2 步)") &&
			tt.HasText("3 条") &&
			tt.HasText("1 条")
	})

	// 2b. Click "×" to remove step #1 (drop_old.sql) -> count drops to 1, restore button appears, and restore works!
	if err := tt.Click("移除步骤 #1 drop_old.sql"); err != nil {
		t.Fatalf("click remove step #1: %v", err)
	}
	tt.Frame()
	if !tt.HasText("确认按序执行 SQL 清单（1 步）") || !tt.HasText("确认在 PROD 按序执行 (1 步)") || !tt.HasText("恢复已移除 (1)") {
		t.Fatalf("expected step #1 removed with count=1 and restore button; texts=%v", tt.Texts())
	}
	// Restore and remove again to verify both paths, then execute ONLY step #2!
	if err := tt.Click("恢复已移除 (1)"); err != nil {
		t.Fatalf("click restore removed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("确认按序执行 SQL 清单（2 步）") {
		t.Fatalf("expected step #1 restored to 2 steps; texts=%v", tt.Texts())
	}
	if err := tt.Click("移除步骤 #1 drop_old.sql"); err != nil {
		t.Fatalf("click remove step #1 again: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认在 PROD 按序执行 (1 步)"); err != nil {
		t.Fatalf("click confirm 1 step: %v", err)
	}
	waitFor("only step #2 executed and step #1 marked skipped", func() bool {
		return tt.HasText("已跳过") && tt.HasText("已完成 1/2")
	})
	mu.Lock()
	gotExecuted := append([]string(nil), executedNames...)
	mu.Unlock()
	if strings.Join(gotExecuted, ",") != "record.sql" {
		t.Fatalf("expected only record.sql to execute after removing drop_old.sql, got %v", gotExecuted)
	}

	// 3. Clicking single-step "执行" opens centered SqlExecuteConfirmModal with line-numbered SQL & 改在 DBX 打开!
	if err := tt.Click("执行"); err != nil {
		t.Fatalf("click single 执行: %v", err)
	}
	waitFor("single SQL confirm modal rendered", func() bool {
		return tt.HasText("确认执行 SQL") &&
			tt.HasText("改在 DBX 打开") &&
			tt.HasText("确认在 PROD 执行") &&
			tt.HasText("weekly_reports")
	})
	if !v.HandleKey(0, ui.KeyEscape) {
		t.Fatal("expected HandleKey(Esc) to dismiss active single SQL modal")
	}
	tt.Frame()
	if v.HasActiveSQLModal() {
		t.Fatal("expected single SQL modal closed after Escape")
	}
}
