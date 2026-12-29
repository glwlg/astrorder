package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDBXExecClientEndpoints(t *testing.T) {
	var gotExecReq DBXExecRequest
	var gotSavedBinding DBXProjectBinding
	var gotDeletedKey string
	var gotCancelledID string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/plugins/dbx-exec/connections":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"connections": []DBXConnection{{
					ID:                  "conn-pg",
					Name:                "analytics-pg",
					DBType:              "postgres",
					Host:                "10.0.0.12",
					Port:                5432,
					Database:            "orders",
					IsProd:              false,
					ProductionDatabases: []string{"orders_prod"},
					Connected:           true,
				}},
			})
		case "/api/v1/plugins/dbx-exec/databases":
			if r.URL.Query().Get("connection_id") != "conn-pg" {
				http.Error(w, `{"detail":"bad connection_id"}`, http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"databases": []string{"orders", "orders_prod"}})
		case "/api/v1/plugins/dbx-exec/schemas":
			if r.URL.Query().Get("connection_id") != "conn-pg" || r.URL.Query().Get("database") != "orders" {
				http.Error(w, `{"detail":"bad schema params"}`, http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"schemas": []string{"public", "analytics"}})
		case "/api/v1/plugins/dbx-exec/bindings":
			switch r.Method {
			case http.MethodGet:
				_ = json.NewEncoder(w).Encode(map[string]any{
					"bindings": []DBXProjectBinding{{
						ProjectKey:   "project:local\x00astrorder",
						WorkspaceKey: "connection:local\x00/repo",
						ProjectLabel: "astrorder",
						Targets: []DBXProjectTarget{{
							ID:             "conn-pg::orders::public",
							ConnectionID:   "conn-pg",
							ConnectionName: "analytics-pg",
							DBType:         "postgres",
							Database:       "orders",
							Schema:         "public",
							IsDefault:      true,
						}},
					}},
				})
			case http.MethodPut:
				_ = json.NewDecoder(r.Body).Decode(&gotSavedBinding)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"binding":  gotSavedBinding,
					"bindings": []DBXProjectBinding{gotSavedBinding},
				})
			case http.MethodDelete:
				gotDeletedKey = r.URL.Query().Get("project_key")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"deleted":  true,
					"bindings": []DBXProjectBinding{},
				})
			}
		case "/api/v1/plugins/dbx-exec/query":
			_ = json.NewDecoder(r.Body).Decode(&gotExecReq)
			if !gotExecReq.Confirmed && gotExecReq.SQL == "DELETE FROM orders" {
				w.WriteHeader(http.StatusPreconditionRequired)
				_ = json.NewEncoder(w).Encode(DBXConfirmRequiredError{
					Detail:               "检测到缺少 WHERE 条件的 DELETE 语句，需要二次确认",
					ConfirmationRequired: true,
					IsProd:               true,
					ConnectionName:       "analytics-pg",
					Database:             "orders_prod",
					Classification: DBXSQLClassification{
						RiskLevel:       "destructive",
						StatementCount:  1,
						PrimaryVerb:     "DELETE",
						Warnings:        []string{"检测到缺少 WHERE 条件的 DELETE 语句"},
						ReadOnlyAllowed: false,
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(DBXExecResult{
				OK:             true,
				QueryID:        gotExecReq.QueryID,
				ConnectionID:   gotExecReq.ConnectionID,
				ConnectionName: "analytics-pg",
				Database:       gotExecReq.Database,
				Schema:         gotExecReq.Schema,
				Classification: DBXSQLClassification{
					RiskLevel:       "read_only",
					StatementCount:  1,
					PrimaryVerb:     "SELECT",
					ReadOnlyAllowed: true,
				},
				Results: []DBXStatementResult{{
					Index: 0,
					Columns: []DBXColumnMeta{
						{Name: "id", DataType: "int8"},
						{Name: "status", DataType: "text"},
					},
					Rows:      [][]any{{float64(101), "paid"}, {float64(102), "pending"}},
					RowCount:  2,
					ElapsedMs: 14,
				}},
				TotalElapsedMs: 14,
			})
		case "/api/v1/plugins/dbx-exec/cancel":
			var body struct {
				QueryID string `json:"query_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotCancelledID = body.QueryID
			_ = json.NewEncoder(w).Encode(DBXCancelResult{OK: true, QueryID: body.QueryID})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewClientWithHTTP(srv.URL, "tok", srv.Client())
	ctx := context.Background()

	conns, err := client.ListDBXExecConnections(ctx)
	if err != nil || len(conns) != 1 || !conns[0].IsDatabaseProd("orders_prod") || conns[0].IsDatabaseProd("orders") {
		t.Fatalf("ListDBXExecConnections = %+v, err=%v", conns, err)
	}

	dbs, err := client.ListDBXExecDatabases(ctx, "conn-pg")
	if err != nil || len(dbs) != 2 || dbs[0] != "orders" {
		t.Fatalf("ListDBXExecDatabases = %v, err=%v", dbs, err)
	}

	schemas, err := client.ListDBXExecSchemas(ctx, "conn-pg", "orders")
	if err != nil || len(schemas) != 2 || schemas[1] != "analytics" {
		t.Fatalf("ListDBXExecSchemas = %v, err=%v", schemas, err)
	}

	bindings, err := client.GetDBXProjectBindings(ctx)
	if err != nil || len(bindings) != 1 || len(bindings[0].Targets) != 1 {
		t.Fatalf("GetDBXProjectBindings = %+v, err=%v", bindings, err)
	}
	if lbl := bindings[0].Targets[0].FormatLabel(); lbl != "analytics-pg · orders · public" {
		t.Fatalf("FormatLabel = %q", lbl)
	}

	saved, all, err := client.SaveDBXProjectBinding(ctx, DBXProjectBinding{
		ProjectKey:   "project:local\x00demo",
		ProjectLabel: "demo",
		Targets: []DBXProjectTarget{{
			ID:             "t1",
			ConnectionID:   "conn-pg",
			ConnectionName: "analytics-pg",
			Database:       "orders",
			IsDefault:      true,
		}},
	})
	if err != nil || saved.ProjectKey != "project:local\x00demo" || len(all) != 1 || gotSavedBinding.ProjectLabel != "demo" {
		t.Fatalf("SaveDBXProjectBinding = %+v, all=%+v, err=%v", saved, all, err)
	}

	deleted, remaining, err := client.DeleteDBXProjectBinding(ctx, "project:local\x00demo")
	if err != nil || !deleted || len(remaining) != 0 || gotDeletedKey != "project:local\x00demo" {
		t.Fatalf("DeleteDBXProjectBinding = (%v, %v, %v)", deleted, remaining, err)
	}

	// Read-only query succeeds directly.
	res, err := client.ExecuteDBXSQL(ctx, DBXExecRequest{
		ConnectionID: "conn-pg",
		Database:     "orders",
		Schema:       "public",
		SQL:          "SELECT id, status FROM orders LIMIT 2",
		SourceKind:   "snippet",
		SessionID:    "sess-1",
		MaxRows:      200,
		TimeoutSecs:  30,
		QueryID:      "dbxq-1",
	})
	if err != nil || !res.OK || len(res.Results) != 1 || res.Results[0].RowCount != 2 || res.Classification.RiskLevel != "read_only" {
		t.Fatalf("ExecuteDBXSQL read-only = %+v, err=%v", res, err)
	}

	// Unconfirmed destructive SQL decodes HTTP 428 into *DBXConfirmRequiredError.
	_, err = client.ExecuteDBXSQL(ctx, DBXExecRequest{
		ConnectionID: "conn-pg",
		Database:     "orders_prod",
		SQL:          "DELETE FROM orders",
		QueryID:      "dbxq-2",
	})
	var confirmErr *DBXConfirmRequiredError
	if !errors.As(err, &confirmErr) {
		t.Fatalf("expected *DBXConfirmRequiredError for HTTP 428, got %T: %v", err, err)
	}
	if !confirmErr.IsProd || confirmErr.Classification.RiskLevel != "destructive" || len(confirmErr.Classification.Warnings) == 0 {
		t.Fatalf("unexpected confirmErr payload: %+v", confirmErr)
	}

	// Cancel returns typed DBXCancelResult.
	cancelRes, err := client.CancelDBXSQL(ctx, "dbxq-running")
	if err != nil || !cancelRes.OK || cancelRes.QueryID != "dbxq-running" || gotCancelledID != "dbxq-running" {
		t.Fatalf("CancelDBXSQL = %+v, err=%v", cancelRes, err)
	}
}
