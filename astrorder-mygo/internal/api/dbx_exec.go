package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// --- Typed DBX Direct SQL Execution & Project Database Binding Client ---
// Matches frontend/src/api/client.ts (/plugins/dbx-exec/*) and
// app-server-go/internal/dbxplugin/{bindings,client,exec_handler,sqlguard}.go 1:1.

// DBXSQLClassification mirrors dbxplugin.SQLClassification & DbxSqlClassification.
type DBXSQLClassification struct {
	RiskLevel       string   `json:"risk_level"` // "read_only" | "write" | "destructive"
	StatementCount  int      `json:"statement_count"`
	PrimaryVerb     string   `json:"primary_verb"`
	Warnings        []string `json:"warnings,omitempty"`
	ReadOnlyAllowed bool     `json:"read_only_allowed"`
	SemanticRisk    string   `json:"semantic_risk,omitempty"`    // "safe" | "caution" | "high_risk"
	SemanticAudited bool     `json:"semantic_audited,omitempty"`
}

// DBXProjectTarget binds one DBX connection + database (+ optional schema) to a project.
type DBXProjectTarget struct {
	ID             string `json:"id"`
	ConnectionID   string `json:"connection_id"`
	ConnectionName string `json:"connection_name"`
	DBType         string `json:"db_type,omitempty"`
	Database       string `json:"database"`
	Schema         string `json:"schema,omitempty"`
	Label          string `json:"label,omitempty"`
	IsProd         bool   `json:"is_prod"`
	IsDefault      bool   `json:"is_default"`
}

// DBXProjectBinding stores all DBX database targets bound to one Astrorder project.
type DBXProjectBinding struct {
	ProjectKey   string             `json:"project_key"`
	WorkspaceKey string             `json:"workspace_key,omitempty"`
	ProjectLabel string             `json:"project_label,omitempty"`
	Targets      []DBXProjectTarget `json:"targets"`
	UpdatedAt    string             `json:"updated_at,omitempty"`
}

// DBXExecRequest matches POST /api/v1/plugins/dbx-exec/query (DbxExecuteRequest).
type DBXExecRequest struct {
	ConnectionID string `json:"connection_id"`
	Database     string `json:"database,omitempty"`
	Schema       string `json:"schema,omitempty"`
	SQL          string `json:"sql"`
	SourceKind   string `json:"source_kind,omitempty"` // "snippet" | "file"
	SourceName   string `json:"source_name,omitempty"`
	ProjectKey   string `json:"project_key,omitempty"`
	WorkspaceKey string `json:"workspace_key,omitempty"`
	SessionID    string `json:"session_id,omitempty"`
	Confirmed    bool   `json:"confirmed,omitempty"`
	MaxRows      int    `json:"max_rows,omitempty"`
	TimeoutSecs  int    `json:"timeout_secs,omitempty"`
	QueryID      string `json:"query_id,omitempty"`
}

// DBXExecResult matches POST /api/v1/plugins/dbx-exec/query response (DbxExecuteResult).
type DBXExecResult struct {
	OK             bool                 `json:"ok"`
	QueryID        string               `json:"query_id,omitempty"`
	ConnectionID   string               `json:"connection_id"`
	ConnectionName string               `json:"connection_name,omitempty"`
	Database       string               `json:"database,omitempty"`
	Schema         string               `json:"schema,omitempty"`
	IsProd         bool                 `json:"is_prod"`
	Classification DBXSQLClassification `json:"classification"`
	Results        []DBXStatementResult `json:"results"`
	TotalElapsedMs int64                `json:"total_elapsed_ms"`
	Truncated      bool                 `json:"truncated,omitempty"`
	Error          string               `json:"error,omitempty"`
}

// DBXCancelResult matches POST /api/v1/plugins/dbx-exec/cancel response.
type DBXCancelResult struct {
	OK      bool   `json:"ok"`
	QueryID string `json:"query_id"`
}

// DBXConfirmRequiredError is returned when POST /api/v1/plugins/dbx-exec/query
// responds with HTTP 428 Precondition Required, instructing the client to obtain
// explicit user confirmation before re-submitting with Confirmed=true.
type DBXConfirmRequiredError struct {
	Detail               string               `json:"detail"`
	ConfirmationRequired bool                 `json:"confirmation_required"`
	IsProd               bool                 `json:"is_prod"`
	ConnectionName       string               `json:"connection_name,omitempty"`
	Database             string               `json:"database,omitempty"`
	Classification       DBXSQLClassification `json:"classification"`
}

func (e *DBXConfirmRequiredError) Error() string {
	if strings.TrimSpace(e.Detail) != "" {
		return e.Detail
	}
	return "该 SQL 需要二次确认后才能执行"
}

// IsDatabaseProd reports whether database on this connection is marked production.
func (c DBXConnection) IsDatabaseProd(database string) bool {
	if c.IsProd {
		return true
	}
	db := strings.TrimSpace(database)
	if db == "" {
		return false
	}
	for _, prodDB := range c.ProductionDatabases {
		if strings.EqualFold(strings.TrimSpace(prodDB), db) {
			return true
		}
	}
	return false
}

// FormatLabel returns the concise human-readable label matching formatTargetLabel() in projectDbStore.ts.
func (t DBXProjectTarget) FormatLabel() string {
	if s := strings.TrimSpace(t.Label); s != "" {
		return s
	}
	parts := make([]string, 0, 3)
	if name := strings.TrimSpace(t.ConnectionName); name != "" {
		parts = append(parts, name)
	} else if id := strings.TrimSpace(t.ConnectionID); id != "" {
		parts = append(parts, id)
	}
	if db := strings.TrimSpace(t.Database); db != "" {
		parts = append(parts, db)
	}
	if sc := strings.TrimSpace(t.Schema); sc != "" {
		parts = append(parts, sc)
	}
	if len(parts) == 0 {
		return "未命名数据库"
	}
	return strings.Join(parts, " · ")
}

// ListDBXExecConnections lists desensitized DBX connections via GET /api/v1/plugins/dbx-exec/connections.
func (c *Client) ListDBXExecConnections(ctx context.Context) ([]DBXConnection, error) {
	return c.ListDBXConnections(ctx)
}

// ListDBXExecDatabases lists databases on a connection via GET /api/v1/plugins/dbx-exec/databases.
func (c *Client) ListDBXExecDatabases(ctx context.Context, connectionID string) ([]string, error) {
	return c.ListDBXDatabases(ctx, connectionID)
}

// ListDBXExecSchemas lists schemas on a connection/database via GET /api/v1/plugins/dbx-exec/schemas.
func (c *Client) ListDBXExecSchemas(ctx context.Context, connectionID, database string) ([]string, error) {
	return c.ListDBXSchemas(ctx, connectionID, database)
}

// GetDBXProjectBindings fetches typed project-database bindings via GET /api/v1/plugins/dbx-exec/bindings.
func (c *Client) GetDBXProjectBindings(ctx context.Context) ([]DBXProjectBinding, error) {
	var res struct {
		Bindings []DBXProjectBinding `json:"bindings"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/plugins/dbx-exec/bindings", nil, &res); err != nil {
		return nil, err
	}
	return res.Bindings, nil
}

// SaveDBXProjectBinding persists a project-database binding via PUT /api/v1/plugins/dbx-exec/bindings.
func (c *Client) SaveDBXProjectBinding(ctx context.Context, binding DBXProjectBinding) (DBXProjectBinding, []DBXProjectBinding, error) {
	var res struct {
		Binding  DBXProjectBinding   `json:"binding"`
		Bindings []DBXProjectBinding `json:"bindings"`
	}
	if err := c.doJSON(ctx, http.MethodPut, "/api/v1/plugins/dbx-exec/bindings", binding, &res); err != nil {
		return DBXProjectBinding{}, nil, err
	}
	return res.Binding, res.Bindings, nil
}

// DeleteDBXProjectBinding removes a project-database binding via DELETE /api/v1/plugins/dbx-exec/bindings?project_key=...
func (c *Client) DeleteDBXProjectBinding(ctx context.Context, projectKey string) (bool, []DBXProjectBinding, error) {
	var res struct {
		Deleted  bool                `json:"deleted"`
		Bindings []DBXProjectBinding `json:"bindings"`
	}
	pathStr := "/api/v1/plugins/dbx-exec/bindings?project_key=" + url.QueryEscape(strings.TrimSpace(projectKey))
	if err := c.doJSON(ctx, http.MethodDelete, pathStr, nil, &res); err != nil {
		return false, nil, err
	}
	return res.Deleted, res.Bindings, nil
}

// ExecuteDBXSQL executes SQL inline via POST /api/v1/plugins/dbx-exec/query.
// If the server enforces confirmation with HTTP 428 Precondition Required, the
// returned error unwraps to *DBXConfirmRequiredError via errors.As.
func (c *Client) ExecuteDBXSQL(ctx context.Context, req DBXExecRequest) (DBXExecResult, error) {
	var res DBXExecResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/plugins/dbx-exec/query", req, &res)
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusPreconditionRequired {
			confirmErr := &DBXConfirmRequiredError{
				Detail:               apiErr.Detail,
				ConfirmationRequired: true,
			}
			if len(apiErr.RawBody) > 0 {
				_ = json.Unmarshal(apiErr.RawBody, confirmErr)
				if strings.TrimSpace(confirmErr.Detail) == "" {
					confirmErr.Detail = apiErr.Detail
				}
			}
			return DBXExecResult{}, confirmErr
		}
		return DBXExecResult{}, err
	}
	return res, nil
}

// CancelDBXSQL cancels an in-flight DBX SQL query via POST /api/v1/plugins/dbx-exec/cancel.
func (c *Client) CancelDBXSQL(ctx context.Context, queryID string) (DBXCancelResult, error) {
	var res DBXCancelResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/plugins/dbx-exec/cancel", map[string]string{
		"query_id": strings.TrimSpace(queryID),
	}, &res)
	return res, err
}
