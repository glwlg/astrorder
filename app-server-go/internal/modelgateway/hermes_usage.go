package modelgateway

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/connections"
	"astrorder.dev/app-server/internal/store"
	_ "modernc.org/sqlite"
)

type hermesNativeUsageRow struct {
	SessionID       string  `json:"session_id"`
	Title           string  `json:"title"`
	Workspace       string  `json:"workspace"`
	Model           string  `json:"model"`
	BillingProvider string  `json:"billing_provider"`
	BillingBaseURL  string  `json:"billing_base_url"`
	Calls           int64   `json:"calls"`
	InputTokens     int64   `json:"input_tokens"`
	OutputTokens    int64   `json:"output_tokens"`
	CacheRead       int64   `json:"cache_read_tokens"`
	CacheWrite      int64   `json:"cache_write_tokens"`
	Reasoning       int64   `json:"reasoning_tokens"`
	CostUSD         float64 `json:"cost_usd"`
	FirstSeen       float64 `json:"first_seen"`
	LastSeen        float64 `json:"last_seen"`
}

type hermesNativeUsagePayload struct {
	Found bool                   `json:"found"`
	Rows  []hermesNativeUsageRow `json:"rows"`
}

// Static Python query run over SSH on remote Linux/WSL Hermes hosts; parameters arrive via stdin JSON.
// ponytail: Hermes session_model_usage tracks per-session cumulative totals (not per-turn timestamps),
// so multi-day sessions attribute to last_seen day until Hermes persists per-turn usage rows.
const remoteHermesUsagePy = `
import json, os, sqlite3, sys
params = json.load(sys.stdin)
profile = (params.get("profile") or "").strip()
since_sec = float(params.get("since_sec") or 0)
until_sec = float(params.get("until_sec") or 0)
home = os.environ.get("HERMES_HOME") or os.path.expanduser("~/.hermes")
if profile and profile != "default":
    db_path = os.path.join(home, "profiles", profile, "state.db")
else:
    db_path = os.path.join(home, "state.db")
if not os.path.isfile(db_path):
    print(json.dumps({"found": False, "rows": []}))
    raise SystemExit(0)
def open_ro(p):
    try:
        c = sqlite3.connect(f"file:{p}?mode=ro", uri=True, timeout=2.0)
        c.execute("SELECT 1 FROM sqlite_master LIMIT 1").fetchone()
        return c
    except Exception:
        return sqlite3.connect(f"file:{p}?immutable=1", uri=True, timeout=2.0)
conn = open_ro(db_path)
cur = conn.cursor()
has_smu = cur.execute("SELECT 1 FROM sqlite_master WHERE type='table' AND name='session_model_usage'").fetchone() is not None
rows = []
if has_smu:
    sql = """
    SELECT u.session_id,
           COALESCE(s.title, ''),
           COALESCE(s.cwd, ''),
           COALESCE(u.model, s.model, ''),
           COALESCE(u.billing_provider, s.billing_provider, ''),
           COALESCE(u.billing_base_url, s.billing_base_url, ''),
           SUM(COALESCE(u.api_call_count, 0)),
           SUM(COALESCE(u.input_tokens, 0)),
           SUM(COALESCE(u.output_tokens, 0)),
           SUM(COALESCE(u.cache_read_tokens, 0)),
           SUM(COALESCE(u.cache_write_tokens, 0)),
           SUM(COALESCE(u.reasoning_tokens, 0)),
           SUM(CASE WHEN COALESCE(u.actual_cost_usd, 0) > 0 THEN u.actual_cost_usd ELSE COALESCE(u.estimated_cost_usd, 0) END),
           MIN(COALESCE(u.first_seen, s.started_at, 0)),
           MAX(COALESCE(u.last_seen, s.last_activity_at, s.started_at, 0))
    FROM session_model_usage u
    LEFT JOIN sessions s ON s.id = u.session_id
    WHERE COALESCE(s.title, '') NOT IN ('转交摘要', '[侧边聊天]')
    GROUP BY u.session_id, u.model, u.billing_provider, u.billing_base_url
    HAVING (SUM(COALESCE(u.input_tokens, 0)) + SUM(COALESCE(u.output_tokens, 0)) + SUM(COALESCE(u.cache_read_tokens, 0)) + SUM(COALESCE(u.cache_write_tokens, 0))) > 0
       AND (? <= 0 OR MAX(COALESCE(u.last_seen, s.last_activity_at, s.started_at, 0)) >= ?)
       AND (? <= 0 OR MAX(COALESCE(u.last_seen, s.last_activity_at, s.started_at, 0)) <= ?)
    """
    for r in cur.execute(sql, (since_sec, since_sec, until_sec, until_sec)):
        rows.append({
            "session_id": r[0] or "", "title": r[1] or "", "workspace": r[2] or "",
            "model": r[3] or "", "billing_provider": r[4] or "", "billing_base_url": r[5] or "",
            "calls": int(r[6] or 0), "input_tokens": int(r[7] or 0), "output_tokens": int(r[8] or 0),
            "cache_read_tokens": int(r[9] or 0), "cache_write_tokens": int(r[10] or 0),
            "reasoning_tokens": int(r[11] or 0), "cost_usd": float(r[12] or 0.0),
            "first_seen": float(r[13] or 0.0), "last_seen": float(r[14] or 0.0),
        })
else:
    sql = """
    SELECT id, COALESCE(title, ''), COALESCE(cwd, ''), COALESCE(model, ''),
           COALESCE(billing_provider, ''), COALESCE(billing_base_url, ''),
           COALESCE(api_call_count, 0), COALESCE(input_tokens, 0), COALESCE(output_tokens, 0),
           COALESCE(cache_read_tokens, 0), COALESCE(cache_write_tokens, 0), COALESCE(reasoning_tokens, 0),
           CASE WHEN COALESCE(actual_cost_usd, 0) > 0 THEN actual_cost_usd ELSE COALESCE(estimated_cost_usd, 0) END,
           COALESCE(started_at, 0), COALESCE(last_activity_at, ended_at, started_at, 0)
    FROM sessions
    WHERE COALESCE(title, '') NOT IN ('转交摘要', '[侧边聊天]')
      AND (COALESCE(input_tokens, 0) + COALESCE(output_tokens, 0) + COALESCE(cache_read_tokens, 0) + COALESCE(cache_write_tokens, 0)) > 0
      AND (? <= 0 OR COALESCE(last_activity_at, ended_at, started_at, 0) >= ?)
      AND (? <= 0 OR COALESCE(last_activity_at, ended_at, started_at, 0) <= ?)
    """
    for r in cur.execute(sql, (since_sec, since_sec, until_sec, until_sec)):
        rows.append({
            "session_id": r[0] or "", "title": r[1] or "", "workspace": r[2] or "",
            "model": r[3] or "", "billing_provider": r[4] or "", "billing_base_url": r[5] or "",
            "calls": int(r[6] or 0), "input_tokens": int(r[7] or 0), "output_tokens": int(r[8] or 0),
            "cache_read_tokens": int(r[9] or 0), "cache_write_tokens": int(r[10] or 0),
            "reasoning_tokens": int(r[11] or 0), "cost_usd": float(r[12] or 0.0),
            "first_seen": float(r[13] or 0.0), "last_seen": float(r[14] or 0.0),
        })
conn.close()
print(json.dumps({"found": True, "rows": rows}, ensure_ascii=False))
`

var remoteHermesUsageCmd = `python3 -c 'import base64,sys;exec(base64.b64decode(sys.argv[1]))' ` + base64.StdEncoding.EncodeToString([]byte(remoteHermesUsagePy))

func (h *Handler) queryNativeHermesUsage(
	ctx context.Context,
	desc directAgentDescriptor,
	sinceMs, untilMs int64,
) (*hermesNativeUsagePayload, error) {
	sinceSec := float64(sinceMs) / 1000.0
	untilSec := float64(untilMs) / 1000.0
	if desc.ConnectionID == "" || desc.ConnectionID == "local" {
		dbPath := resolveLocalHermesStateDB(desc.ProfileName)
		if dbPath == "" {
			return &hermesNativeUsagePayload{Found: false}, nil
		}
		return queryLocalHermesStateDB(ctx, dbPath, sinceSec, untilSec)
	}
	sshConn, err := h.store.GetSSHConnection(ctx, desc.ConnectionID)
	if err != nil || sshConn == nil {
		return nil, errors.New("ssh connection unavailable")
	}
	reqBytes, _ := json.Marshal(map[string]any{
		"profile":   desc.ProfileName,
		"since_sec": sinceSec,
		"until_sec": untilSec,
	})
	rawOut, err := connections.RunSSHCommand(ctx, sshConn, strings.NewReader(string(reqBytes)), remoteHermesUsageCmd, 15*time.Second, 8*1024*1024)
	if err != nil {
		return nil, err
	}
	var payload hermesNativeUsagePayload
	if err := json.Unmarshal(rawOut, &payload); err != nil {
		return nil, err
	}
	return &payload, nil
}

func resolveLocalHermesStateDB(profile string) string {
	home := strings.TrimSpace(os.Getenv("HERMES_HOME"))
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil || userHome == "" {
			return ""
		}
		home = filepath.Join(userHome, ".hermes")
	}
	p := strings.TrimSpace(profile)
	var cand string
	if p != "" && p != "default" {
		cand = filepath.Join(home, "profiles", p, "state.db")
	} else {
		cand = filepath.Join(home, "state.db")
	}
	if info, err := os.Stat(cand); err == nil && !info.IsDir() {
		return cand
	}
	return ""
}

func queryLocalHermesStateDB(ctx context.Context, dbPath string, sinceSec, untilSec float64) (*hermesNativeUsagePayload, error) {
	dsn := "file:" + filepath.ToSlash(dbPath) + "?mode=ro&_busy_timeout=2000"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	var smuCheck int
	hasSMU := db.QueryRowContext(ctx, `SELECT 1 FROM sqlite_master WHERE type='table' AND name='session_model_usage'`).Scan(&smuCheck) == nil

	var query string
	if hasSMU {
		query = `
		SELECT u.session_id,
		       COALESCE(s.title, ''),
		       COALESCE(s.cwd, ''),
		       COALESCE(u.model, s.model, ''),
		       COALESCE(u.billing_provider, s.billing_provider, ''),
		       COALESCE(u.billing_base_url, s.billing_base_url, ''),
		       SUM(COALESCE(u.api_call_count, 0)),
		       SUM(COALESCE(u.input_tokens, 0)),
		       SUM(COALESCE(u.output_tokens, 0)),
		       SUM(COALESCE(u.cache_read_tokens, 0)),
		       SUM(COALESCE(u.cache_write_tokens, 0)),
		       SUM(COALESCE(u.reasoning_tokens, 0)),
		       SUM(CASE WHEN COALESCE(u.actual_cost_usd, 0) > 0 THEN u.actual_cost_usd ELSE COALESCE(u.estimated_cost_usd, 0) END),
		       MIN(COALESCE(u.first_seen, s.started_at, 0)),
		       MAX(COALESCE(u.last_seen, s.last_activity_at, s.started_at, 0))
		FROM session_model_usage u
		LEFT JOIN sessions s ON s.id = u.session_id
		WHERE COALESCE(s.title, '') NOT IN ('转交摘要', '[侧边聊天]')
		GROUP BY u.session_id, u.model, u.billing_provider, u.billing_base_url
		HAVING (SUM(COALESCE(u.input_tokens, 0)) + SUM(COALESCE(u.output_tokens, 0)) + SUM(COALESCE(u.cache_read_tokens, 0)) + SUM(COALESCE(u.cache_write_tokens, 0))) > 0
		   AND (? <= 0 OR MAX(COALESCE(u.last_seen, s.last_activity_at, s.started_at, 0)) >= ?)
		   AND (? <= 0 OR MAX(COALESCE(u.last_seen, s.last_activity_at, s.started_at, 0)) <= ?)`
	} else {
		query = `
		SELECT id,
		       COALESCE(title, ''),
		       COALESCE(cwd, ''),
		       COALESCE(model, ''),
		       COALESCE(billing_provider, ''),
		       COALESCE(billing_base_url, ''),
		       COALESCE(api_call_count, 0),
		       COALESCE(input_tokens, 0),
		       COALESCE(output_tokens, 0),
		       COALESCE(cache_read_tokens, 0),
		       COALESCE(cache_write_tokens, 0),
		       COALESCE(reasoning_tokens, 0),
		       CASE WHEN COALESCE(actual_cost_usd, 0) > 0 THEN actual_cost_usd ELSE COALESCE(estimated_cost_usd, 0) END,
		       COALESCE(started_at, 0),
		       COALESCE(last_activity_at, ended_at, started_at, 0)
		FROM sessions
		WHERE COALESCE(title, '') NOT IN ('转交摘要', '[侧边聊天]')
		  AND (COALESCE(input_tokens, 0) + COALESCE(output_tokens, 0) + COALESCE(cache_read_tokens, 0) + COALESCE(cache_write_tokens, 0)) > 0
		  AND (? <= 0 OR COALESCE(last_activity_at, ended_at, started_at, 0) >= ?)
		  AND (? <= 0 OR COALESCE(last_activity_at, ended_at, started_at, 0) <= ?)`
	}

	rows, err := db.QueryContext(ctx, query, sinceSec, sinceSec, untilSec, untilSec)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := &hermesNativeUsagePayload{Found: true}
	for rows.Next() {
		var r hermesNativeUsageRow
		if err := rows.Scan(
			&r.SessionID, &r.Title, &r.Workspace, &r.Model, &r.BillingProvider, &r.BillingBaseURL,
			&r.Calls, &r.InputTokens, &r.OutputTokens, &r.CacheRead, &r.CacheWrite, &r.Reasoning,
			&r.CostUSD, &r.FirstSeen, &r.LastSeen,
		); err != nil {
			continue
		}
		out.Rows = append(out.Rows, r)
	}
	return out, nil
}

func isHermesGatewayRoutedRow(row hermesNativeUsageRow, gatewayHostPrefix string) bool {
	bp := strings.ToLower(strings.TrimSpace(row.BillingProvider))
	switch bp {
	case "ocx", "opencodex", "magpie", "custom":
		return true
	}
	if gatewayHostPrefix != "" {
		base := strings.ToLower(strings.TrimSpace(row.BillingBaseURL))
		if strings.HasPrefix(base, gatewayHostPrefix) {
			return true
		}
	}
	return false
}

func (h *Handler) recordNativeHermesUsageRows(
	ctx context.Context,
	agg *directUsageAggregate,
	desc directAgentDescriptor,
	rows []hermesNativeUsageRow,
	directOnly bool,
	gatewayHostPrefix string,
) {
	acctLabel := desc.ConnectionName
	if directOnly {
		acctLabel = "直连 · " + desc.ConnectionName
	}
	sessMap := map[string]*directSessionRow{}
	sessModelTokens := map[string]int64{}

	for _, r := range rows {
		if directOnly && isHermesGatewayRoutedRow(r, gatewayHostPrefix) {
			continue
		}
		rowTot := r.InputTokens + r.OutputTokens + r.CacheRead + r.CacheWrite
		if rowTot <= 0 && r.Calls <= 0 {
			continue
		}
		calls := r.Calls
		if calls <= 0 {
			calls = 1
		}
		model := strings.TrimSpace(r.Model)
		if model == "" {
			model = "hermes-default"
		}
		tsSec := int64(r.LastSeen)
		if tsSec <= 0 {
			tsSec = int64(r.FirstSeen)
		}
		slotTime := time.Now().In(time.Local)
		if tsSec > 0 {
			slotTime = time.Unix(tsSec, 0).In(time.Local)
		}
		day := slotTime.Format("2006-01-02")
		tot := magpieTotals{
			Calls:      calls,
			Input:      r.InputTokens,
			Output:     r.OutputTokens,
			CacheRead:  r.CacheRead,
			CacheWrite: r.CacheWrite,
			Reasoning:  r.Reasoning,
			Cost:       r.CostUSD,
		}
		agg.record("hermes", model, acctLabel, day, slotTime, desc, tot)

		sr := sessMap[r.SessionID]
		if sr == nil {
			title := strings.TrimSpace(r.Title)
			ws := strings.TrimSpace(r.Workspace)
			if storedSess, sErr := h.store.GetSession(ctx, desc.AgentID, r.SessionID); sErr == nil && storedSess != nil {
				storedTitle := strings.TrimSpace(strField(storedSess, "title"))
				storedWS := strings.TrimSpace(strField(storedSess, "workspace"))
				if storedWS != "" {
					ws = storedWS
				}
				if !store.IsPlaceholderSessionTitle(storedTitle, r.SessionID) {
					title = storedTitle
				}
			}
			if title == "" || store.IsPlaceholderSessionTitle(title, r.SessionID) {
				title = store.DisplaySessionTitle(title, r.SessionID, ws, desc.AgentID)
			}
			if title == "" {
				title = r.SessionID
			}
			sr = &directSessionRow{
				SessionID:      r.SessionID,
				AgentID:        desc.AgentID,
				AgentName:      desc.Name,
				AgentKind:      desc.Kind,
				ConnectionID:   desc.ConnectionID,
				ConnectionName: desc.ConnectionName,
				Title:          title,
				Workspace:      ws,
				Model:          model,
				UpdatedAt:      slotTime.UTC().Format(time.RFC3339),
			}
			sessMap[r.SessionID] = sr
			agg.ActiveSessions++
			if agSum := agg.Agents[desc.AgentID]; agSum != nil {
				agSum.Sessions++
			}
		}
		sr.Requests += calls
		sr.InputTokens += r.InputTokens
		sr.OutputTokens += r.OutputTokens
		sr.CacheRead += r.CacheRead
		sr.CacheWrite += r.CacheWrite
		sr.Reasoning += r.Reasoning
		sr.TotalTokens += rowTot
		if rowTot > sessModelTokens[r.SessionID] {
			sessModelTokens[r.SessionID] = rowTot
			sr.Model = model
		}
		if up := slotTime.UTC().Format(time.RFC3339); up > sr.UpdatedAt {
			sr.UpdatedAt = up
		}
	}

	for _, sr := range sessMap {
		agg.Sessions = append(agg.Sessions, *sr)
	}
}
