package chat

import (
	"context"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func TestClassifySQLAndRequiresConfirmation(t *testing.T) {
	cases := []struct {
		name        string
		sql         string
		wantRisk    string
		wantConfirm bool
		wantMulti   bool
	}{
		{
			name:        "simple SELECT read-only",
			sql:         "SELECT id, status FROM orders WHERE created_at >= NOW() - INTERVAL '7 days' LIMIT 20;",
			wantRisk:    "read_only",
			wantConfirm: false,
		},
		{
			name:        "leading comments before SELECT",
			sql:         "-- daily summary\n/* comment */\nSELECT COUNT(*) FROM invoices;",
			wantRisk:    "read_only",
			wantConfirm: false,
		},
		{
			name:        "CTE WITH SELECT read-only",
			sql:         "WITH recent AS (SELECT * FROM orders LIMIT 50) SELECT status, COUNT(*) FROM recent GROUP BY 1;",
			wantRisk:    "read_only",
			wantConfirm: false,
		},
		{
			name:        "CTE WITH DELETE requires confirmation",
			sql:         "WITH stale AS (SELECT id FROM sessions WHERE expired = true) DELETE FROM sessions WHERE id IN (SELECT id FROM stale);",
			wantRisk:    "write",
			wantConfirm: true,
		},
		{
			name:        "SELECT FOR UPDATE is row-locking write",
			sql:         "SELECT id FROM accounts WHERE id = 1 FOR UPDATE;",
			wantRisk:    "write",
			wantConfirm: true,
		},
		{
			name:        "EXPLAIN read-only vs EXPLAIN ANALYZE write",
			sql:         "EXPLAIN SELECT * FROM users;",
			wantRisk:    "read_only",
			wantConfirm: false,
		},
		{
			name:        "EXPLAIN ANALYZE requires confirmation",
			sql:         "EXPLAIN ANALYZE SELECT * FROM users;",
			wantRisk:    "write",
			wantConfirm: true,
		},
		{
			name:        "INSERT requires confirmation",
			sql:         "INSERT INTO audit_logs(action) VALUES ('ping');",
			wantRisk:    "write",
			wantConfirm: true,
		},
		{
			name:        "UPDATE without WHERE is destructive",
			sql:         "UPDATE orders SET status = 'cancelled';",
			wantRisk:    "destructive",
			wantConfirm: true,
		},
		{
			name:        "DELETE without WHERE is destructive",
			sql:         "DELETE FROM temp_jobs;",
			wantRisk:    "destructive",
			wantConfirm: true,
		},
		{
			name:        "DELETE with WHERE is write",
			sql:         "DELETE FROM temp_jobs WHERE id = 42;",
			wantRisk:    "write",
			wantConfirm: true,
		},
		{
			name:        "DROP TABLE is destructive",
			sql:         "DROP TABLE legacy_cache;",
			wantRisk:    "destructive",
			wantConfirm: true,
		},
		{
			name:        "ALTER TABLE is destructive",
			sql:         "ALTER TABLE orders ADD COLUMN note TEXT;",
			wantRisk:    "destructive",
			wantConfirm: true,
		},
		{
			name:        "dollar-quoted PG string containing semicolons stays single statement",
			sql:         "SELECT $$a;b;DELETE FROM users;$$ AS literal_text;",
			wantRisk:    "read_only",
			wantConfirm: false,
			wantMulti:   false,
		},
		{
			name:        "multi-statement read-only still requires confirmation",
			sql:         "SELECT 1; SELECT 2;",
			wantRisk:    "read_only",
			wantConfirm: true,
			wantMulti:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cls := ClassifySQL(tc.sql)
			if cls.RiskLevel != tc.wantRisk {
				t.Fatalf("RiskLevel = %q, want %q (cls=%+v)", cls.RiskLevel, tc.wantRisk, cls)
			}
			if (!cls.ReadOnlyAllowed) != tc.wantConfirm || RequiresSQLConfirmation(tc.sql) != tc.wantConfirm {
				t.Fatalf("ReadOnlyAllowed = %v, wantConfirm = %v (cls=%+v)", cls.ReadOnlyAllowed, tc.wantConfirm, cls)
			}
			if (cls.StatementCount > 1) != tc.wantMulti {
				t.Fatalf("StatementCount = %d, wantMulti = %v", cls.StatementCount, tc.wantMulti)
			}
		})
	}
}

func TestSQLResultFormatters(t *testing.T) {
	affected := int64(3)
	res := api.DBXExecResult{
		OK:             true,
		ConnectionID:   "conn-pg",
		ConnectionName: "核心订单库",
		Database:       "orders_prod",
		Schema:         "public",
		IsProd:         true,
		TotalElapsedMs: 42,
		Results: []api.DBXStatementResult{
			{
				Index: 0,
				Columns: []api.DBXColumnMeta{
					{Name: "order_no", DataType: "varchar"},
					{Name: "amount", DataType: "numeric"},
					{Name: "note", DataType: "text"},
				},
				Rows: [][]any{
					{"ORD-1001", float64(299), "hello, \"world\""},
					{"ORD-1002", float64(45.5), nil},
				},
				RowCount:  2,
				ElapsedMs: 30,
			},
			{
				Index:        1,
				AffectedRows: &affected,
				ElapsedMs:    12,
			},
		},
	}

	csvOut := FormatSQLResultCSV(res, 0)
	if !strings.Contains(csvOut, "order_no,amount,note") ||
		!strings.Contains(csvOut, `ORD-1001,299,"hello, ""world"""`) ||
		!strings.Contains(csvOut, "ORD-1002,45.5,") {
		t.Fatalf("unexpected CSV:\n%s", csvOut)
	}

	jsonOut := FormatSQLResultJSON(res)
	if !strings.Contains(jsonOut, `"connection_name": "核心订单库"`) || !strings.Contains(jsonOut, `"ORD-1001"`) {
		t.Fatalf("unexpected JSON:\n%s", jsonOut)
	}

	mdOut := FormatSQLResultMarkdown(res, "select_orders.sql", "SELECT order_no, amount, note FROM orders LIMIT 2;")
	for _, want := range []string{"SQL 执行成功", "[PROD]", "42 ms", "| order_no | amount | note |", "ORD-1001", "NULL", "影响行数：3"} {
		if !strings.Contains(mdOut, want) {
			t.Fatalf("Markdown missing %q:\n%s", want, mdOut)
		}
	}

	if got := FormatCellDisplay(nil, 20); got != "NULL" {
		t.Fatalf("FormatCellDisplay(nil) = %q, want NULL", got)
	}
	if got := FormatCellDisplay("line1\nline2", 40); got != "line1 ↵ line2" {
		t.Fatalf("FormatCellDisplay newline = %q", got)
	}
}

func TestResolveProjectDBXIdentityAndTargets(t *testing.T) {
	sess := api.Session{ID: "s1", AgentID: "agy-1", ProjectID: "proj-order", Workspace: "/repo/orders"}
	proj := api.Project{ID: "proj-order", ProjectID: "proj-order", ProjectName: "Orders", Workspace: "/repo/orders"}
	id := ResolveProjectDBXIdentity(sess, proj, true, nil)
	if id.ProjectKey != "proj-order" || !strings.HasSuffix(id.WorkspaceKey, "\x00/repo/orders") {
		t.Fatalf("unexpected identity: %+v", id)
	}

	rt := newLinkageRuntime()
	rt.dbxBindings = []api.DBXProjectBinding{
		{
			ProjectKey:   "proj-order",
			WorkspaceKey: "/repo/orders",
			Targets: []api.DBXProjectTarget{
				{ID: "t-ro", ConnectionID: "c1", ConnectionName: "Analytics PG", Database: "orders_ro", IsDefault: false},
				{ID: "t-prod", ConnectionID: "c2", ConnectionName: "Orders Prod", Database: "orders", IsProd: true, IsDefault: true},
			},
		},
	}
	snap := viewSnapshot{SessionKey: "agy-1:s1", Session: sess, HasSession: true, Project: proj, HasProject: true}

	targets, active, fromBinding := resolveDBXTargets(rt, snap)
	if !fromBinding || len(targets) != 2 || active == nil || active.ID != "t-prod" {
		t.Fatalf("unexpected bound targets: fromBinding=%v len=%d active=%+v", fromBinding, len(targets), active)
	}

	// Override for active session
	rt.dbxTargetOverride[snap.SessionKey] = "t-ro"
	_, active2, _ := resolveDBXTargets(rt, snap)
	if active2 == nil || active2.ID != "t-ro" {
		t.Fatalf("session override did not take effect: %+v", active2)
	}

	// Fallback to live DBX connections when no project binding exists
	rt2 := newLinkageRuntime()
	rt2.dbxConnections = []api.DBXConnection{
		{ID: "conn-local", Name: "Local SQLite", DBType: "sqlite", Database: "dev.db"},
	}
	targets2, active3, fromBinding2 := resolveDBXTargets(rt2, snap)
	if fromBinding2 || len(targets2) != 1 || active3 == nil || active3.ConnectionID != "conn-local" {
		t.Fatalf("unexpected fallback targets: fromBinding=%v len=%d active=%+v", fromBinding2, len(targets2), active3)
	}
}

func TestExtractMessageLinkagesAndClassifiers(t *testing.T) {
	md := strings.Join([]string{
		"请按以下顺序执行迁移脚本：",
		"1. [001_schema.sql](migrations/001_schema.sql#L5)",
		"2. `migrations/002_seed.sql`",
		"",
		"CI 流水线：https://git.corp.local/core/orders/-/pipelines/8821 与 https://git.corp.local/core/orders/-/merge_requests/409",
		"相关上下文：/noosphere?realm=realm_work&tab=codex · /meetings/meeting_q4_sync · /inbox · ent_order_engine · todo_991",
		"",
		"```sql",
		"-- fenced references must NOT be extracted as chips:",
		"-- migrations/ignored_in_fence.sql Pipeline #99999 ent_ignored_123",
		"SELECT 1;",
		"```",
	}, "\n")

	ext := ExtractMessageLinkages(md, "/repo/orders")
	if len(ext.SQLFiles) != 2 {
		t.Fatalf("SQLFiles = %+v, want 2", ext.SQLFiles)
	}
	if ext.SQLFiles[0].FileName != "001_schema.sql" || ext.SQLFiles[0].Line != 5 || ext.SQLFiles[1].FileName != "002_seed.sql" {
		t.Fatalf("unexpected SQLFiles order/fields: %+v", ext.SQLFiles)
	}

	kinds := make(map[string]int)
	for _, ch := range ext.EntityChips {
		kinds[ch.Kind]++
		if strings.Contains(ch.Label, "99999") || strings.Contains(ch.Label, "ent_ignored_123") {
			t.Fatalf("fenced token leaked into EntityChips: %+v", ch)
		}
	}
	if kinds["gitlab"] < 2 || kinds["noosphere"] < 2 || kinds["meeting"] < 1 || kinds["todo"] < 2 {
		t.Fatalf("missing expected entity chip categories: kinds=%v chips=%+v", kinds, ext.EntityChips)
	}

	if got := StripShellPromptPrefix("$ kubectl get pods\n[ops@prod ~]$ uptime"); got != "kubectl get pods\nuptime" {
		t.Fatalf("StripShellPromptPrefix = %q", got)
	}
	if !IsDangerousShellCommand("rm -rf /tmp/old") || !IsDangerousShellCommand("kubectl delete pod api-0") || IsDangerousShellCommand("kubectl get pods -n prod") {
		t.Fatalf("IsDangerousShellCommand mismatch")
	}
	if !IsMermaidBlock("mermaid", "flowchart TD\nA --> B") || !IsMermaidBlock("", "sequenceDiagram\nA->>B: hi") {
		t.Fatalf("IsMermaidBlock failed")
	}
	ms := ParseMermaidSummary("flowchart TD\nA[下单] --> B[支付]\nB --> C[履约]")
	if ms.DiagramKind != "FLOWCHART" || ms.EdgeCount != 2 {
		t.Fatalf("ParseMermaidSummary = %+v", ms)
	}
	if k, _, ok := ArtifactBlockKind("html", "<html><body>hi</body></html>"); !ok || k != "html" {
		t.Fatalf("ArtifactBlockKind html failed: %q %v", k, ok)
	}
	if k, _, ok := ArtifactBlockKind("xml", `<mxfile><diagram id="1"></diagram></mxfile>`); !ok || k != "drawio" {
		t.Fatalf("ArtifactBlockKind drawio failed: %q %v", k, ok)
	}
	if k, _, ok := ArtifactBlockKind("json", `{"type":"excalidraw","elements":[]}`); !ok || k != "excalidraw" {
		t.Fatalf("ArtifactBlockKind excalidraw failed: %q %v", k, ok)
	}
	if !looksLikeInlineCodeFileRef("internal/features/chat/linkages.go:42") || looksLikeInlineCodeFileRef("rm -rf /tmp/foo.txt") {
		t.Fatalf("looksLikeInlineCodeFileRef failed")
	}
}

func TestDBXSQLExecutionAndPluginLinkagesEndToEndUI(t *testing.T) {
	ui.TakeTurn(t)
	var (
		mu              sync.Mutex
		execReqs        []api.DBXExecRequest
		canceledQueryID string
		bastionReqs     []api.BastionExecRequest
		capturedNoo     []api.NoosphereCaptureRequest
		blockCancelGate = make(chan struct{})
		queryHitCh      = make(chan string, 4)
		blockNextQuery  atomic.Bool
		require428Next  atomic.Bool
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/plugins/dbx-exec/bindings":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"bindings": []api.DBXProjectBinding{
					{
						ProjectKey:   "proj-commerce",
						WorkspaceKey: "/repo/commerce",
						ProjectLabel: "电商核心库",
						Targets: []api.DBXProjectTarget{
							{
								ID:             "tgt-pg-analytics",
								ConnectionID:   "conn-pg-1",
								ConnectionName: "Orders Analytics PG",
								Database:       "commerce_prod",
								Schema:         "public",
								DBType:         "postgres",
								IsDefault:      true,
							},
						},
					},
				},
			})

		case "/api/v1/plugins/dbx-exec/connections":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"connections": []api.DBXConnection{
					{ID: "conn-pg-1", Name: "Orders Analytics PG", DBType: "postgres", Database: "commerce_prod"},
					{ID: "conn-mysql-2", Name: "Legacy MySQL", DBType: "mysql", Database: "billing"},
				},
			})

		case "/api/v1/plugins/dbx-exec/query":
			var req api.DBXExecRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			execReqs = append(execReqs, req)
			mu.Unlock()
			select {
			case queryHitCh <- req.QueryID:
			default:
			}
			if blockNextQuery.Swap(false) {
				select {
				case <-blockCancelGate:
				case <-r.Context().Done():
					return
				}
			}
			if require428Next.Swap(false) && !req.Confirmed {
				w.WriteHeader(http.StatusPreconditionRequired)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"detail":                "目标库标记为生产环境，请确认执行",
					"confirmation_required": true,
					"is_prod":               true,
					"classification": api.DBXSQLClassification{
						RiskLevel:       "write",
						ReadOnlyAllowed: false,
						PrimaryVerb:     "SELECT",
					},
				})
				return
			}
			if strings.Contains(strings.ToUpper(req.SQL), "DELETE") {
				aff := int64(3)
				_ = json.NewEncoder(w).Encode(api.DBXExecResult{
					OK:             true,
					QueryID:        req.QueryID,
					ConnectionID:   req.ConnectionID,
					ConnectionName: "Orders Analytics PG",
					Database:       "commerce_prod",
					TotalElapsedMs: 14,
					Results: []api.DBXStatementResult{
						{Index: 0, AffectedRows: &aff, ElapsedMs: 14},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(api.DBXExecResult{
				OK:             true,
				QueryID:        req.QueryID,
				ConnectionID:   req.ConnectionID,
				ConnectionName: "Orders Analytics PG",
				Database:       "commerce_prod",
				Schema:         "public",
				TotalElapsedMs: 28,
				Results: []api.DBXStatementResult{
					{
						Index: 0,
						Columns: []api.DBXColumnMeta{
							{Name: "region", DataType: "varchar"},
							{Name: "order_count", DataType: "bigint"},
							{Name: "gmv_cny", DataType: "numeric"},
							{Name: "avg_latency_ms", DataType: "int4"},
						},
						Rows: [][]any{
							{"华东大区", float64(1842), "¥486,920.00", float64(42)},
							{"华南大区", float64(1395), "¥352,180.50", float64(38)},
							{"华北大区", float64(1108), "¥289,440.00", float64(46)},
							{"西南大区", float64(674), "¥164,890.00", float64(51)},
						},
						RowCount:  4,
						ElapsedMs: 28,
					},
				},
			})

		case "/api/v1/plugins/dbx-exec/cancel":
			var body struct {
				QueryID string `json:"query_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			canceledQueryID = body.QueryID
			mu.Unlock()
			select {
			case <-blockCancelGate:
			default:
				close(blockCancelGate)
			}
			_ = json.NewEncoder(w).Encode(api.DBXCancelResult{OK: true, QueryID: body.QueryID})

		case "/api/v1/ext/bastion-ssh/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.BastionSessionSummary{
					{
						ID:             "bs-1",
						Title:          "prod-gw-01",
						Host:           "10.0.1.8",
						Port:           22,
						Username:       "ops",
						State:          "connected",
						BoundSessionID: "sess-sql-1",
						BoundAgentID:   "agy-1",
					},
				},
			})

		case "/api/v1/ext/bastion-ssh/sessions/bs-1/exec":
			var req api.BastionExecRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			bastionReqs = append(bastionReqs, req)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.BastionExecResult{
				RunID:      "run-b1",
				SessionID:  "bs-1",
				OK:         true,
				Command:    req.Command,
				Output:     "orders-api-7d9f  1/1  Running  0  4h",
				ExitCode:   0,
				DurationMS: 19,
			})

		case "/api/v1/noosphere/capture":
			var req api.NoosphereCaptureRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			capturedNoo = append(capturedNoo, req)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		case "/api/v1/files/raw":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("SELECT region, COUNT(*) FROM orders GROUP BY region;"))

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	defer func() {
		select {
		case <-blockCancelGate:
		default:
			close(blockCancelGate)
		}
	}()

	st := state.NewStore()
	st.ApplyBootstrap(api.BootstrapPayload{
		Agents: []api.Agent{{ID: "agy-1", Name: "Antigravity", Kind: "agy", Status: "online"}},
		Projects: []api.Project{{
			ID: "proj-commerce", ProjectID: "proj-commerce", ProjectName: "电商核心库", Workspace: "/repo/commerce",
		}},
		Sessions: []api.Session{{
			ID: "sess-sql-1", AgentID: "agy-1", ProjectID: "proj-commerce",
			Title: "订单大区 GMV 排查与联动", Workspace: "/repo/commerce", Status: "idle",
		}},
	})
	st.SetActiveSession("agy-1", "sess-sql-1")
	st.SetEnabledPlugins(map[string]bool{
		"dbx-viewer":       true,
		"gitlab-ci-viewer": true,
		"bastion-ssh":      true,
	})

	sqlReadOnly := "SELECT region, COUNT(*) AS order_count, SUM(gmv) AS gmv_cny, AVG(latency_ms) AS avg_latency_ms\nFROM orders\nWHERE created_at >= CURRENT_DATE - INTERVAL '7 days'\nGROUP BY region\nORDER BY order_count DESC;"
	sqlDelete := "DELETE FROM temp_order_locks WHERE id = 99;"
	shellSafe := "$ kubectl get pods -n commerce"
	mermaidSrc := "flowchart LR\n  Order[创建订单] --> Pay[支付校验]\n  Pay --> Fulfill[履约出库]"
	drawioSrc := `<mxfile><diagram id="d1" name="OrderFlow"></diagram></mxfile>`

	assistantMD := strings.Join([]string{
		"已完成近 7 天各大区 GMV 与延迟统计，可直接点击 **执行 SQL** 查看实时结果，或点击 **在 DBX 打开** 进行表结构下钻：",
		"",
		"```sql",
		sqlReadOnly,
		"```",
		"",
		"配套发布与排查入口：",
		"- 清理过期锁脚本：[001_cleanup_locks.sql](migrations/001_cleanup_locks.sql) 与 [002_verify_gmv.sql](migrations/002_verify_gmv.sql)",
		"- 发布流水线：https://git.corp.local/commerce/api/-/pipelines/9042 · 相关会议：/meetings/meeting_gmv_review · 识海实体：ent_orders_gmv",
		"",
		"```mermaid",
		mermaidSrc,
		"```",
	}, "\n")

	msg := api.Message{
		ID:        "msg-asst-1",
		Role:      "assistant",
		Kind:      "message",
		Model:     "claude-sonnet-4-6",
		Text:      assistantMD,
		CreatedAt: "2026-12-29T10:15:00Z",
	}
	st.SetMessages("agy-1", "sess-sql-1", []api.Message{
		{ID: "msg-user-1", Role: "user", Kind: "message", Text: "帮我统计近 7 天各大区订单量和 GMV，并给出排查流水线与迁移脚本清单。", CreatedAt: "2026-12-29T10:14:30Z"},
		msg,
	}, "")

	var openedSidecarTabs []state.SidecarTab
	var sidecarMu sync.Mutex
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	v := New(st, client, Callbacks{
		OnOpenSidecar: func(tab state.SidecarTab) {
			sidecarMu.Lock()
			openedSidecarTabs = append(openedSidecarTabs, tab)
			sidecarMu.Unlock()
			st.OpenSidecar(tab)
		},
	})
	defer resetLinkagesForTest(v)

	// Dedicated harness that invokes ensureMarkdownOptions + configureMarkdownLinkages +
	// markdown.View + renderMessageLinkages + renderNoosphereSyncReceipt so this test verifies
	// every linkage end-to-end both before and after chat/stream.go hooks are wired.
	renderLinkageView := func() {
		c := ui.Current()
		v.bindContexts(c)
		p := theme.For(false)
		c.SetTheme(theme.UITheme(false))
		snap := v.snapshot()
		v.ensureMarkdownOptions(p, &snap)
		v.configureMarkdownLinkages()
		parsed := parseAssistantMessageBody(msg, snap.Session)

		ui.ScrollView().Key("linkage-test-scroll").Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.CanvasBg)).Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Padding(20, 28), style.Gap(12)).Children(func() {
				markdown.View(parsed.CleanText, &v.mdOpts)
				ui.Dynamic(func() {
					_ = v.store.RevSig().Get()
					v.linkagesRev.Track()
					v.streamRev.Track()
					v.localRev.Track()
					curSnap := v.snapshot()
					curP := theme.For(curSnap.Dark)
					v.renderMessageLinkages(curP, &curSnap, msg, parsed)
					v.renderNoosphereSyncReceipt(curP, msg.ID, &noosphereSyncReceipt{
						EntitiesCount:  2,
						PrimaryRealmID: "realm_commerce",
						EntityRefs: []noosphereSyncEntityRef{
							{ID: "ent_orders_engine", Label: "订单引擎", RealmID: "realm_commerce"},
							{ID: "ent_risk_limit", Label: "风控限流", RealmID: "realm_commerce"},
						},
					})
					v.renderFooterLinkageActions(curP, msg.ID, parsed.CleanText)
				})
			})
		})
	}

	tt := ui.NewTester(renderLinkageView, 1280, 1020)
	t.Cleanup(tt.Close)
	rt := linkagesFor(v)

	// Wait for DBX project binding hydration.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		rt.mu.RLock()
		ready := rt.dbxHydrated
		rt.mu.RUnlock()
		if ready {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tt.Frame()

	if !tt.HasText("Orders Analytics PG · commerce_prod") {
		t.Fatalf("expected hydrated DBX target badge, texts=%v", tt.Texts())
	}

	// 1. Click "执行 SQL" on the read-only SQL block -> executes immediately and renders tabular result!
	if err := tt.Click("执行 SQL"); err != nil {
		t.Fatalf("click 执行 SQL: %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("华东大区") && tt.HasText("28 ms") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tt.Frame()

	for _, want := range []string{"执行成功", "28 ms", "4 行", "region", "order_count", "gmv_cny", "华东大区", "¥486,920.00", "复制 CSV", "复制 JSON", "引用结果到输入框", "在 DBX 打开", "交付执行清单 · 3 步 SQL", "按序串行执行", "已完成 1/3", "GitLab Pipeline #9042", "FLOWCHART"} {
		if !tt.HasText(want) {
			t.Fatalf("missing expected SQL/linkage UI text %q; texts=%v", want, tt.Texts())
		}
	}

	// Capture visual verification PNG when requested!
	if outPath := strings.TrimSpace(os.Getenv("AUDIT_CHAT_LINKAGES_PNG")); outPath != "" {
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(outPath), err)
		}
		f, err := os.Create(outPath)
		if err != nil {
			t.Fatalf("create %s: %v", outPath, err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			_ = f.Close()
			t.Fatalf("encode png: %v", err)
		}
		_ = f.Close()
	}

	// 2. Quote SQL result into composer!
	if err := tt.Click("引用结果到输入框"); err != nil {
		t.Fatalf("click 引用结果到输入框: %v", err)
	}
	tt.Frame()
	var composerText string
	st.Read(func(s *state.State) { composerText = s.Composer.Input })
	if !strings.Contains(composerText, "华东大区") || !strings.Contains(composerText, "| region |") {
		t.Fatalf("expected SQL result quoted into composer, got %q", composerText)
	}

	// 3. Click "在 DBX 打开" -> opens Sidecar "dbx" tab with handoff SQL!
	if err := tt.Click("在 DBX 打开"); err != nil {
		t.Fatalf("click 在 DBX 打开: %v", err)
	}
	tt.Frame()
	var selPath, selContent string
	st.Read(func(s *state.State) {
		selPath = s.Sidecar.SelectedFilePath
		selContent = s.Sidecar.SelectedFileContent
	})
	if !strings.HasPrefix(selPath, dbxSQLHandoffPrefix) || !strings.Contains(selContent, "SELECT region") {
		t.Fatalf("DBX handoff state mismatch: path=%q content=%q", selPath, selContent)
	}

	// 4. Click Mermaid "侧栏预览" -> opens SidecarPreview with inline-preview:mermaid:!
	if err := tt.Click("侧栏预览"); err != nil {
		t.Fatalf("click Mermaid 侧栏预览: %v", err)
	}
	tt.Frame()
	st.Read(func(s *state.State) { selPath = s.Sidecar.SelectedFilePath })
	if !strings.HasPrefix(selPath, inlinePreviewPrefix+"mermaid:") {
		t.Fatalf("expected inline mermaid preview handoff, got %q", selPath)
	}

	// 5. Click GitLab Pipeline chip -> opens Sidecar "gitlab" tab!
	if err := tt.Click("GitLab Pipeline #9042"); err != nil {
		t.Fatalf("click GitLab Pipeline chip: %v", err)
	}
	tt.Frame()
	sidecarMu.Lock()
	lastTab := openedSidecarTabs[len(openedSidecarTabs)-1]
	sidecarMu.Unlock()
	if lastTab != sidecarTabGitLab {
		t.Fatalf("expected Sidecar gitlab tab, got %q", lastTab)
	}

	// 6. Expand Noosphere Sync Receipt & click entity chip -> navigates to RouteNoosphere!
	if err := tt.Click("明细"); err != nil {
		t.Fatalf("click Noosphere receipt 明细: %v", err)
	}
	tt.Frame()
	if err := tt.Click("订单引擎"); err != nil {
		t.Fatalf("click Noosphere entity chip: %v", err)
	}
	tt.Frame()
	var curRoute state.Route
	st.Read(func(s *state.State) { curRoute = s.ActiveRoute })
	if curRoute != state.RouteNoosphere {
		t.Fatalf("expected RouteNoosphere after clicking sync receipt entity, got %q", curRoute)
	}

	// 7. Quick Capture to Noosphere -> open bar & save!
	if err := tt.Click("记入识海"); err != nil {
		t.Fatalf("click 记入识海: %v", err)
	}
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("click 保存: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		mu.Lock()
		n := len(capturedNoo)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	if len(capturedNoo) != 1 {
		mu.Unlock()
		t.Fatalf("expected 1 Noosphere capture request, got %d", len(capturedNoo))
	}
	mu.Unlock()

	// 8. Safety guard for write/DDL SQL + HTTP 428 + Cancel in-flight query!
	snap := v.snapshot()
	_, activeTarget, _ := resolveDBXTargets(rt, snap)
	v.triggerDBXSQLRun(rt, snap, "write-test", sqlDelete, "snippet", "delete_locks.sql", "", activeTarget, false)
	rt.mu.RLock()
	hasConfirm := rt.dbxPendingConfirm["write-test"] != nil
	rt.mu.RUnlock()
	if !hasConfirm {
		t.Fatal("expected write SQL to open safety confirmation guard before executing")
	}
	mu.Lock()
	beforeCount := len(execReqs)
	mu.Unlock()

	// Confirm and execute write SQL
	v.triggerDBXSQLRun(rt, snap, "write-test", sqlDelete, "snippet", "delete_locks.sql", "", activeTarget, true)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(execReqs)
		mu.Unlock()
		if n > beforeCount {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	lastExec := execReqs[len(execReqs)-1]
	mu.Unlock()
	if !lastExec.Confirmed {
		t.Fatalf("expected Confirmed=true on confirmed write query, got %+v", lastExec)
	}

	// HTTP 428 server-enforced confirmation triggers confirm banner even on SELECT
	require428Next.Store(true)
	v.triggerDBXSQLRun(rt, snap, "prod-428", "SELECT 1;", "snippet", "prod_check.sql", "", activeTarget, false)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		rt.mu.RLock()
		cf := rt.dbxPendingConfirm["prod-428"]
		rt.mu.RUnlock()
		if cf != nil && cf.Target.IsProd {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	rt.mu.RLock()
	if rt.dbxPendingConfirm["prod-428"] == nil {
		rt.mu.RUnlock()
		t.Fatal("expected HTTP 428 to open server-enforced confirmation banner")
	}
	rt.mu.RUnlock()

	// Cancel in-flight SQL query invokes /api/v1/plugins/dbx-exec/cancel!
	blockNextQuery.Store(true)
	v.triggerDBXSQLRun(rt, snap, "cancel-test", "SELECT pg_sleep(10);", "snippet", "slow.sql", "", activeTarget, false)
	select {
	case <-queryHitCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for slow query to reach server")
	}
	v.cancelDBXSQLRun(rt, "cancel-test")
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		cid := canceledQueryID
		mu.Unlock()
		if cid != "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	if canceledQueryID == "" {
		mu.Unlock()
		t.Fatal("expected CancelDBXSQL to hit /api/v1/plugins/dbx-exec/cancel")
	}
	mu.Unlock()

	// 9. Bastion SSH bash block + Draw.io artifact block test!
	v.ensureBastionHydrated(rt)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		rt.mu.RLock()
		bReady := rt.bastionHydrated
		rt.mu.RUnlock()
		if bReady {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	bSessions := resolveBastionSessionsForChat(rt, snap)
	if len(bSessions) != 1 || bSessions[0].ID != "bs-1" {
		t.Fatalf("unexpected resolved bastion sessions: %+v", bSessions)
	}
	v.triggerBastionShellRun(rt, "b-safe", bSessions[0], shellSafe, false)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		rt.mu.RLock()
		br := rt.bastionRuns["b-safe"]
		ok := br != nil && !br.Running && br.Result != nil
		rt.mu.RUnlock()
		if ok {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	v.fillBastionTerminal(bSessions[0], "uptime")
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(bastionReqs)
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	fillReq := bastionReqs[len(bastionReqs)-1]
	mu.Unlock()
	if !fillReq.Raw || fillReq.SendEnter == nil || *fillReq.SendEnter {
		t.Fatalf("expected fillBastionTerminal to send Raw=true SendEnter=false, got %+v", fillReq)
	}

	// Dangerous shell command requires confirmation
	v.triggerBastionShellRun(rt, "b-danger", bSessions[0], "rm -rf /var/tmp/x", false)
	rt.mu.RLock()
	if rt.bastionPendingConfirm["b-danger"] == nil {
		rt.mu.RUnlock()
		t.Fatal("expected dangerous shell command to require confirmation")
	}
	rt.mu.RUnlock()

	// Draw.io inline artifact handoff
	k, title, ok := ArtifactBlockKind("xml", drawioSrc)
	if !ok || k != "drawio" {
		t.Fatalf("expected drawio artifact kind, got %q %v", k, ok)
	}
	v.openInlineArtifactInSidecar(k, title, drawioSrc)
	st.Read(func(s *state.State) { selPath = s.Sidecar.SelectedFilePath })
	if !strings.HasPrefix(selPath, inlinePreviewPrefix+"drawio:") {
		t.Fatalf("expected drawio inline preview handoff, got %q", selPath)
	}

	// 10. Verify REAL chat.View.Render() live integration!
	st.Navigate(state.RouteChat, "")
	st.SetCollabStageCollapsed(true)
	fullTT := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}, 1280, 960)
	t.Cleanup(fullTT.Close)
	fullTT.Frame()
	fullTT.Frame()
	for _, want := range []string{"Orders Analytics PG · commerce_prod", "执行 SQL", "执行成功", "华东大区", "¥486,920.00", "交付执行清单 · 3 步 SQL", "按序串行执行", "GitLab Pipeline #9042"} {
		if !fullTT.HasText(want) {
			t.Fatalf("live chat.View.Render missing %q; texts=%v", want, fullTT.Texts())
		}
	}
	if fullOut := strings.TrimSpace(os.Getenv("AUDIT_CHAT_FULL_VIEW_PNG")); fullOut != "" {
		if err := os.MkdirAll(filepath.Dir(fullOut), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(fullOut), err)
		}
		f, err := os.Create(fullOut)
		if err != nil {
			t.Fatalf("create %s: %v", fullOut, err)
		}
		if err := png.Encode(f, fullTT.Image()); err != nil {
			_ = f.Close()
			t.Fatalf("encode png: %v", err)
		}
		_ = f.Close()
	}
}

func TestMarkdown10StreamRevealedOnLinkLoadImageAndCodeWrap(t *testing.T) {
	ui.TakeTurn(t)
	st, sess := makeSeededStore()

	// 1. Live streaming markdown.Stream + md.Revealed() lifecycle
	st.Update(func(s *state.State) {
		key := sess.Key()
		if cur, ok := s.Sessions[key]; ok {
			cur.Status = "running"
			s.Sessions[key] = cur
		}
		s.Messages[key] = []api.Message{
			{ID: "u-s1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "user", Kind: "message", Text: "流式测试"},
			{ID: "a-s1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "assistant", Kind: "message", Text: "第一段输出\n\n```go\nconst longLine = \"0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz\"\n"},
		}
		s.StreamingMessageIDs[key] = map[string]bool{"a-s1": true}
	})

	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(makeTinyPNG(t))
	}))
	defer imgSrv.Close()

	client := api.NewClientWithHTTP(imgSrv.URL, "tok", imgSrv.Client())
	v := New(st, client, Callbacks{})
	defer resetLinkagesForTest(v)

	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}, 1280, 900)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Advance(150 * time.Millisecond)

	// Finish stream -> closing fence arrives + reveal finishes -> footer & wrap toggle active.
	st.Update(func(s *state.State) {
		key := sess.Key()
		if cur, ok := s.Sessions[key]; ok {
			cur.Status = "idle"
			s.Sessions[key] = cur
		}
		s.Messages[key][1].Text = "第一段输出\n\n```go\nconst longLine = \"0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz\"\n```\n\n参考 [官方文档](https://example.com/docs) 全部完成。"
		delete(s.StreamingMessageIDs, key)
	})
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()

	if !tt.HasText("全部完成。") {
		t.Fatalf("expected completed streamed markdown text, texts=%v", tt.Texts())
	}
	if !tt.HasText("换行") {
		t.Fatalf("expected code block 换行 toggle button, texts=%v", tt.Texts())
	}

	// 2. Toggle code block Wrap <-> Scroll while keeping ShareSelection intact
	if err := tt.Click("换行"); err != nil {
		t.Fatalf("click 换行 failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("滚动") {
		t.Fatalf("expected wrap button flipped to 滚动, texts=%v", tt.Texts())
	}
	if err := tt.Click("滚动"); err != nil {
		t.Fatalf("click 滚动 failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("换行") {
		t.Fatalf("expected wrap button flipped back to 换行, texts=%v", tt.Texts())
	}

	// 3. OnLink bool contract: clicking external link opens via bridge.OpenExternal -> c.OpenURL;
	// #anchor -> false (framework handles), unsafe/http/file -> true.
	if err := tt.Click("官方文档"); err != nil {
		t.Fatalf("click markdown external link failed: %v", err)
	}
	tt.Frame()
	if urls := tt.OpenedURLs(); len(urls) == 0 || urls[len(urls)-1] != "https://example.com/docs" {
		t.Fatalf("expected OpenedURLs to contain https://example.com/docs, got %v", urls)
	}
	if v.mdOpts.OnLink == nil {
		t.Fatal("expected v.mdOpts.OnLink initialized")
	}
	if handled := v.mdOpts.OnLink("#section-heading"); handled {
		t.Fatal("expected OnLink(#section-heading) to return false so framework scrolls to anchor")
	}
	if handled := v.mdOpts.OnLink("javascript:alert(1)"); !handled {
		t.Fatal("expected OnLink(javascript:...) to return true (suppressed)")
	}
	if handled := v.mdOpts.OnLink("https://example.com/docs"); !handled {
		t.Fatal("expected OnLink(https://...) to return true")
	}
	if handled := v.mdOpts.OnLink("internal/features/chat/linkages.go:42"); !handled {
		t.Fatal("expected OnLink(local file) to return true")
	}

	// 4. LoadImage(ctx, url) loads image cleanly and respects canceled ctx
	if v.mdOpts.LoadImage == nil {
		t.Fatal("expected v.mdOpts.LoadImage initialized")
	}
	src, err := v.mdOpts.LoadImage(context.Background(), imgSrv.URL+"/pic.png")
	if err != nil || src == nil {
		t.Fatalf("LoadImage valid URL failed: src=%v err=%v", src, err)
	}
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := v.mdOpts.LoadImage(canceledCtx, imgSrv.URL+"/uncached-canceled.png"); err == nil {
		t.Fatal("expected LoadImage with canceled context to return error")
	}

	// 5. Verify zero 1.0 reactive diagnostics violations
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("unexpected owned writes: %v", ow)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
}
