package chat

import (
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/sidecar"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const (
	sidecarTabDBX        state.SidecarTab = "dbx"
	sidecarTabBastion    state.SidecarTab = "bastion"
	sidecarTabGitLab     state.SidecarTab = "gitlab"
	inlinePreviewPrefix                   = "inline-preview:"
	dbxSQLHandoffPrefix                   = "dbx-sql:"
	maxInlineTableRows                    = 25
	maxInlineTableCols                    = 16
	dbxDefaultMaxRows                     = 200
	dbxDefaultTimeoutSec                  = 30
)

var (
	linkageRegistry sync.Map // map[*View]*linkageRuntime
	dbxQuerySeq     atomic.Uint64
)

type linkageRuntime struct {
	mu sync.RWMutex

	// DBX bindings, connections & execution runs
	dbxBindings        []api.DBXProjectBinding
	dbxConnections     []api.DBXConnection
	dbxHydrated        bool
	dbxLoading         bool
	dbxLastErr         string
	dbxFetchedAt       time.Time
	dbxTargetOverride  map[string]string // sessionKey -> target.ID
	dbxSelectorOpenKey string            // block/runbook key whose inline DB picker is open
	dbxRuns            map[string]*sqlRunState
	dbxPendingConfirm  map[string]*sqlConfirmState
	dbxFileStatus      map[string]string // "file:<path>" -> "ok" | "err"

	// Bastion SSH sessions & command runs
	bastionSessions       []api.BastionSessionSummary
	bastionHydrated       bool
	bastionLoading        bool
	bastionFetchedAt      time.Time
	bastionSelected       map[string]string // blockKey -> bastion session ID
	bastionRuns           map[string]*bastionRunState
	bastionPendingConfirm map[string]*bastionConfirmState

	// Code-block UI toggles
	codeWrapOverrides map[string]bool
	mermaidShowSource map[string]bool

	// Quick capture to Noosphere inline bar
	captureMsgID   string
	captureTitle   string
	captureKind    string
	captureRealmID string
	captureSaving  bool

	// Per-message parsed linkages cache (zero regex work while scrolling!)
	msgCache map[string]extractedMessageLinkages
	hasSvc   bool
	lastSvc  ui.Services
}

func (rt *linkageRuntime) rememberServices(c *ui.Context) {
	if c == nil {
		return
	}
	rt.mu.Lock()
	rt.lastSvc = c.Services()
	rt.hasSvc = true
	rt.mu.Unlock()
}

func writeLinkageClipboard(c *ui.Context, rt *linkageRuntime, text string) {
	if c != nil {
		c.Services().WriteClipboard(text)
		return
	}
	if rt != nil {
		rt.mu.RLock()
		has := rt.hasSvc
		svc := rt.lastSvc
		rt.mu.RUnlock()
		if has {
			svc.WriteClipboard(text)
			return
		}
	}
	go mygo.Clipboard.WriteText(text)
}

type sqlRunState struct {
	ID          string
	QueryID     string
	SourceKind  string // "snippet" | "file"
	SourceLabel string
	SourcePath  string
	SQL         string
	Target      api.DBXProjectTarget
	Running     bool
	Result      *api.DBXExecResult
	Err         string
	Collapsed   bool
	ActiveStmt  int
	CopiedKind  string // "csv" | "json" | "md"
	CopiedUntil time.Time
	StartedAt   time.Time
	CancelFn    context.CancelFunc
}

type sqlConfirmState struct {
	RunKey         string
	SourceKind     string
	SourceLabel    string
	SourcePath     string
	SQL            string
	Target         api.DBXProjectTarget
	Classification api.DBXSQLClassification
	Detail         string
}

type bastionRunState struct {
	BlockKey     string
	SessionID    string
	SessionTitle string
	Command      string
	Running      bool
	Result       *api.BastionExecResult
	Err          string
}

type bastionConfirmState struct {
	BlockKey     string
	SessionID    string
	SessionTitle string
	Host         string
	Port         int
	Username     string
	Command      string
}

type projectDBXIdentity struct {
	ProjectKey   string
	WorkspaceKey string
	ProjectLabel string
}

type messageSQLFileRef struct {
	Path        string
	DisplayPath string
	FileName    string
	Line        int
}

type messageEntityChip struct {
	Kind      string // "gitlab" | "noosphere" | "meeting" | "todo"
	Label     string
	Subtitle  string
	Target    string
	RealmID   string
	Pipeline  int64
	Route     state.Route
	SubTab    string
	SidecarTo state.SidecarTab
}

type extractedMessageLinkages struct {
	SQLFiles    []messageSQLFileRef
	EntityChips []messageEntityChip
}

func linkagesFor(v *View) *linkageRuntime {
	if v == nil {
		return newLinkageRuntime()
	}
	if existing, ok := linkageRegistry.Load(v); ok {
		return existing.(*linkageRuntime)
	}
	rt := newLinkageRuntime()
	actual, _ := linkageRegistry.LoadOrStore(v, rt)
	return actual.(*linkageRuntime)
}

func newLinkageRuntime() *linkageRuntime {
	return &linkageRuntime{
		dbxTargetOverride:     make(map[string]string),
		dbxRuns:               make(map[string]*sqlRunState),
		dbxPendingConfirm:     make(map[string]*sqlConfirmState),
		dbxFileStatus:         make(map[string]string),
		bastionSelected:       make(map[string]string),
		bastionRuns:           make(map[string]*bastionRunState),
		bastionPendingConfirm: make(map[string]*bastionConfirmState),
		codeWrapOverrides:     make(map[string]bool),
		mermaidShowSource:     make(map[string]bool),
		msgCache:              make(map[string]extractedMessageLinkages),
	}
}

func resetLinkagesForTest(v *View) {
	if v != nil {
		linkageRegistry.Delete(v)
	}
}

// --- Language, File & Safety Classifiers (1:1 WebView Parity) ---

var sqlLanguageSet = map[string]bool{
	"sql": true, "postgresql": true, "postgres": true, "pgsql": true, "plpgsql": true,
	"mysql": true, "mariadb": true, "sqlite": true, "tsql": true, "mssql": true,
	"plsql": true, "oracle": true, "ddl": true, "dml": true, "clickhouse": true,
	"duckdb": true, "snowflake": true, "bigquery": true, "hql": true, "hive": true,
}

var shellLanguageSet = map[string]bool{
	"bash": true, "sh": true, "shell": true, "zsh": true, "console": true,
	"linux": true, "k8s": true, "kubernetes": true, "cmd": true,
}

var (
	reSQLFileExt      = regexp.MustCompile(`(?i)\.(?:sql|ddl|psql|plpgsql|plsql|tsql)$`)
	reMermaidStarter  = regexp.MustCompile(`^(?:flowchart|graph|sequenceDiagram|classDiagram|stateDiagram(?:-v2)?|erDiagram|gantt|pie|mindmap|timeline|gitGraph|journey)\b`)
	reShellPrompt     = regexp.MustCompile(`^\s*(?:\[[^\]]+\][#$]\s*|\$\s+)`)
	reDangerousShell  = regexp.MustCompile(`(?i)(^|[\s;|&])(rm|rmdir|shred|dd|mkfs(\.[a-z0-9]+)?|fdisk|parted|reboot|shutdown|poweroff|halt|kill|pkill|killall|chmod|chown|iptables|nft|firewall-cmd)\b|\b(systemctl\s+(stop|restart|reload|disable)|kubectl\s+(delete|drain|cordon|edit|patch|apply|replace|scale|rollout)|docker\s+(rm|rmi|stop|kill|prune|restart)|sed\s+[^\n]*-i)\b|>\s*/dev/`)
	reShellCmdPrefix  = regexp.MustCompile(`(?i)^(?:bash|sh|zsh|fish|python3?|node|npm|npx|pnpm|yarn|uv|go|git|docker|kubectl|helm|kustomize|curl|wget|rm|cp|mv|cat|head|tail|grep|rg|find|ls|cd|chmod|chown|sudo|env|powershell|pwsh|cmd|make|cargo|pytest|vitest)\s+`)
	reShellSyntax     = regexp.MustCompile("(?:&&|\\|\\||[|;`$<>]|\\s--?[a-zA-Z0-9])")
	reCodexVisualize  = regexp.MustCompile("\uE200visualize\uE202([^\uE201]+)\uE201")
	reGitLabPipeline  = regexp.MustCompile(`(?i)https?://[^\s)\]>"'` + "`" + `]+/-/pipelines/(\d+)`)
	reGitLabJob       = regexp.MustCompile(`(?i)https?://[^\s)\]>"'` + "`" + `]+/-/jobs/(\d+)`)
	reGitLabMR        = regexp.MustCompile(`(?i)https?://[^\s)\]>"'` + "`" + `]+/-/merge_requests/(\d+)`)
	rePipelineHash    = regexp.MustCompile(`(?i)\bPipeline\s+#(\d{2,})\b`)
	reInAppNoosphere  = regexp.MustCompile(`(?i)(?:^|[\s(\[<：:])(/noosphere(?:\?[^\s)\]>"'` + "`" + `]*)?)`)
	reInAppMeetings   = regexp.MustCompile(`(?i)(?:^|[\s(\[<：:])(/meetings(?:/[A-Za-z0-9_-]+)?(?:\?[^\s)\]>"'` + "`" + `]*)?)`)
	reInAppInbox      = regexp.MustCompile(`(?i)(?:^|[\s(\[<：:])(/(?:inbox|todos)(?:\?[^\s)\]>"'` + "`" + `]*)?)`)
	reEntityIDToken   = regexp.MustCompile(`\b((?:ent|mem|pri|meeting|todo|preflight)_[A-Za-z0-9_-]{3,40})\b`)
	reSQLTableExtract = regexp.MustCompile(`(?is)^(select|insert|update|delete|alter|create|drop|truncate|with|explain|show|grant|revoke)\b[\s\S]{0,120}?\b(?:from|into|table|index|view|update|join)\s+["` + "`" + `\[]?([a-zA-Z0-9_.-]+)["` + "`" + `\]]?`)
	reSQLVerbOnly     = regexp.MustCompile(`(?i)^(select|insert|update|delete|alter|create|drop|with|explain|show|grant|revoke)\b`)
)

// IsSQLLanguage reports whether lang is a SQL dialect supported by DBX direct execution.
func IsSQLLanguage(lang string) bool {
	return sqlLanguageSet[strings.ToLower(strings.TrimSpace(lang))]
}

// IsShellLanguage reports whether lang is a shell language eligible for Bastion SSH execution.
func IsShellLanguage(lang string) bool {
	return shellLanguageSet[strings.ToLower(strings.TrimSpace(lang))]
}

// IsSQLFilePath reports whether raw names a SQL script file (.sql, .ddl, .psql, etc.).
func IsSQLFilePath(raw string) bool {
	clean, _, _ := parseLocalFileHrefWithLine(raw)
	if clean == "" {
		clean = strings.TrimSpace(raw)
	}
	if idx := strings.IndexAny(clean, "?#"); idx >= 0 {
		clean = clean[:idx]
	}
	return clean != "" && reSQLFileExt.MatchString(clean)
}

// IsMermaidBlock reports whether a fenced code block is a Mermaid diagram.
func IsMermaidBlock(lang, code string) bool {
	if strings.EqualFold(strings.TrimSpace(lang), "mermaid") {
		return true
	}
	return reMermaidStarter.MatchString(strings.TrimSpace(code))
}

// ArtifactBlockKind detects inline previewable artifact code blocks (html, svg, drawio, excalidraw).
func ArtifactBlockKind(lang, code string) (kind string, title string, ok bool) {
	l := strings.ToLower(strings.TrimSpace(lang))
	trimmed := strings.TrimSpace(code)
	switch l {
	case "html", "htm":
		return "html", "HTML 交互预览.html", true
	case "svg":
		return "svg", "SVG 矢量图.svg", true
	case "drawio", "mxfile":
		return "drawio", "流程图.drawio", true
	case "excalidraw":
		return "excalidraw", "手绘白板.excalidraw", true
	case "xml":
		if strings.Contains(trimmed, "<mxfile") || strings.Contains(trimmed, "<mxGraphModel") {
			return "drawio", "流程图.drawio", true
		}
		if strings.HasPrefix(trimmed, "<svg") {
			return "svg", "SVG 矢量图.svg", true
		}
	case "json":
		if strings.Contains(trimmed, `"type": "excalidraw"`) || strings.Contains(trimmed, `"type":"excalidraw"`) {
			return "excalidraw", "手绘白板.excalidraw", true
		}
	}
	return "", "", false
}

// StripShellPromptPrefix removes leading "$ " or "[user@host]# " prompts from shell snippets.
func StripShellPromptPrefix(raw string) string {
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	out := make([]string, 0, len(lines))
	for _, ln := range lines {
		ln = strings.TrimRight(ln, "\r")
		out = append(out, reShellPrompt.ReplaceAllString(ln, ""))
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// IsDangerousShellCommand matches plugins/official/bastion-ssh/src/bastionStore.ts 1:1.
func IsDangerousShellCommand(cmd string) bool {
	s := strings.TrimSpace(cmd)
	return s != "" && reDangerousShell.MatchString(s)
}

// extractCodexVisualizations strips \uE200visualize\uE202{"path":"...html"}\uE201 envelopes
// matching frontend/src/components/CodexVisualization.tsx 1:1.
func extractCodexVisualizations(text string) (cleaned string, paths []string) {
	if !strings.Contains(text, "\uE200visualize\uE202") {
		return text, nil
	}
	seen := make(map[string]bool)
	cleaned = reCodexVisualize.ReplaceAllStringFunc(text, func(raw string) string {
		sub := reCodexVisualize.FindStringSubmatch(raw)
		if len(sub) < 2 {
			return raw
		}
		var payload struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal([]byte(sub[1]), &payload); err != nil {
			return raw
		}
		p := strings.TrimSpace(payload.Path)
		lower := strings.ToLower(p)
		if p == "" || (!strings.HasSuffix(lower, ".html") && !strings.HasSuffix(lower, ".htm")) {
			return raw
		}
		if strings.ContainsAny(p, "\r\n\x00") || strings.HasPrefix(p, "//") {
			return raw
		}
		isAbs := strings.HasPrefix(p, "/") || (len(p) >= 3 && unicode.IsLetter(rune(p[0])) && p[1] == ':' && (p[2] == '/' || p[2] == '\\'))
		if !isAbs {
			return raw
		}
		if !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
		return ""
	})
	return cleaned, paths
}

// --- SQL Lexical Classifier & Safety Guard (1:1 sqlSafety.ts & app-server-go sqlguard.go) ---

type sqlToken struct {
	text  string
	upper string
	kind  string // "word" | "semi" | "lparen" | "rparen" | "other"
}

var (
	sqlDestructiveVerbs = map[string]bool{
		"DROP": true, "TRUNCATE": true, "ALTER": true, "CREATE": true,
		"GRANT": true, "REVOKE": true, "RENAME": true,
	}
	sqlTransactionVerbs = map[string]bool{
		"BEGIN": true, "START": true, "COMMIT": true, "ROLLBACK": true,
		"SAVEPOINT": true, "RELEASE": true, "XA": true,
	}
	sqlWriteVerbs = map[string]bool{
		"INSERT": true, "MERGE": true, "REPLACE": true, "UPSERT": true, "COPY": true,
		"LOAD": true, "CALL": true, "EXEC": true, "EXECUTE": true, "DO": true,
		"SET": true, "RESET": true, "LOCK": true, "UNLOCK": true, "VACUUM": true,
		"ANALYZE": true, "ANALYSE": true, "REINDEX": true, "CLUSTER": true,
		"REFRESH": true, "PREPARE": true, "DEALLOCATE": true, "COMMENT": true,
		"ATTACH": true, "DETACH": true,
	}
	sqlReadVerbs = map[string]bool{
		"SELECT": true, "SHOW": true, "DESCRIBE": true, "DESC": true,
		"VALUES": true, "TABLE": true,
	}
)

func isSQLWordStart(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || b == '_'
}

func isSQLWordContinue(b byte) bool {
	return isSQLWordStart(b) || (b >= '0' && b <= '9')
}

func matchSQLDollarTag(s string, pos int) string {
	if pos+1 >= len(s) || s[pos] != '$' {
		return ""
	}
	if s[pos+1] == '$' {
		return "$$"
	}
	if !isSQLWordStart(s[pos+1]) {
		return ""
	}
	for i := pos + 2; i < len(s); i++ {
		if s[i] == '$' {
			return s[pos : i+1]
		}
		if !isSQLWordContinue(s[i]) {
			return ""
		}
	}
	return ""
}

func tokenizeSQL(input string) []sqlToken {
	var tokens []sqlToken
	n := len(input)
	for i := 0; i < n; {
		ch := input[i]
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' || ch == '\f' {
			i++
			continue
		}
		// -- line comment
		if ch == '-' && i+1 < n && input[i+1] == '-' {
			i += 2
			for i < n && input[i] != '\n' {
				i++
			}
			continue
		}
		// /* nested block comment */
		if ch == '/' && i+1 < n && input[i+1] == '*' {
			depth := 1
			i += 2
			for i < n && depth > 0 {
				if input[i] == '/' && i+1 < n && input[i+1] == '*' {
					depth++
					i += 2
					continue
				}
				if input[i] == '*' && i+1 < n && input[i+1] == '/' {
					depth--
					i += 2
					continue
				}
				i++
			}
			continue
		}
		// 'single-quoted string'
		if ch == '\'' {
			i++
			for i < n {
				if input[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if input[i] == '\'' {
					i++
					if i < n && input[i] == '\'' {
						i++
						continue
					}
					break
				}
				i++
			}
			tokens = append(tokens, sqlToken{kind: "other"})
			continue
		}
		// "double-quoted identifier" or `backtick identifier`
		if ch == '"' || ch == '`' {
			q := ch
			i++
			for i < n {
				if input[i] == q {
					i++
					if i < n && input[i] == q {
						i++
						continue
					}
					break
				}
				i++
			}
			tokens = append(tokens, sqlToken{kind: "other"})
			continue
		}
		// PostgreSQL dollar-quoted literal
		if ch == '$' {
			if tag := matchSQLDollarTag(input, i); tag != "" {
				i += len(tag)
				if end := strings.Index(input[i:], tag); end >= 0 {
					i += end + len(tag)
				} else {
					i = n
				}
				tokens = append(tokens, sqlToken{kind: "other"})
				continue
			}
		}
		switch ch {
		case ';':
			tokens = append(tokens, sqlToken{text: ";", upper: ";", kind: "semi"})
			i++
		case '(':
			tokens = append(tokens, sqlToken{text: "(", upper: "(", kind: "lparen"})
			i++
		case ')':
			tokens = append(tokens, sqlToken{text: ")", upper: ")", kind: "rparen"})
			i++
		default:
			if isSQLWordStart(ch) {
				start := i
				i++
				for i < n && isSQLWordContinue(input[i]) {
					i++
				}
				w := input[start:i]
				tokens = append(tokens, sqlToken{text: w, upper: strings.ToUpper(w), kind: "word"})
			} else {
				i++
			}
		}
	}
	return tokens
}

func splitSQLStatements(sql string) [][]sqlToken {
	toks := tokenizeSQL(sql)
	var stmts [][]sqlToken
	var cur []sqlToken
	depth := 0
	for _, tok := range toks {
		switch tok.kind {
		case "lparen":
			depth++
		case "rparen":
			if depth > 0 {
				depth--
			}
		case "semi":
			if depth == 0 {
				if len(cur) > 0 {
					stmts = append(stmts, cur)
					cur = nil
				}
				continue
			}
		}
		cur = append(cur, tok)
	}
	if len(cur) > 0 {
		stmts = append(stmts, cur)
	}
	return stmts
}

func sqlHasTopLevelWord(toks []sqlToken, target string) bool {
	depth := 0
	for _, tok := range toks {
		switch tok.kind {
		case "lparen":
			depth++
		case "rparen":
			if depth > 0 {
				depth--
			}
		case "word":
			if depth == 0 && tok.upper == target {
				return true
			}
		}
	}
	return false
}

func sqlContainsAnyWord(toks []sqlToken, targets ...string) bool {
	for _, tok := range toks {
		if tok.kind != "word" {
			continue
		}
		for _, t := range targets {
			if tok.upper == t {
				return true
			}
		}
	}
	return false
}

func sqlHasRowLockClause(toks []sqlToken) bool {
	for i := 0; i < len(toks); i++ {
		if toks[i].kind != "word" || toks[i].upper != "FOR" {
			continue
		}
		for j := i + 1; j < len(toks) && j <= i+4; j++ {
			if toks[j].kind != "word" {
				break
			}
			if toks[j].upper == "UPDATE" || toks[j].upper == "SHARE" {
				return true
			}
			if toks[j].upper == "NO" || toks[j].upper == "KEY" {
				continue
			}
			break
		}
	}
	return false
}

func classifySingleSQLStmt(toks []sqlToken) (verb, risk string, warnings []string) {
	firstIdx := -1
	for i, tok := range toks {
		if tok.kind == "word" {
			firstIdx = i
			break
		}
	}
	if firstIdx < 0 {
		return "", "write", []string{"未识别出有效 SQL 关键字"}
	}
	verb = toks[firstIdx].upper
	rest := toks[firstIdx+1:]

	if sqlDestructiveVerbs[verb] {
		return verb, "destructive", []string{fmt.Sprintf("包含 DDL 或权限变更语句（%s）", verb)}
	}
	if sqlTransactionVerbs[verb] {
		return verb, "write", []string{fmt.Sprintf("包含事务控制语句（%s）", verb)}
	}
	if verb == "DELETE" || verb == "UPDATE" {
		if !sqlHasTopLevelWord(rest, "WHERE") {
			return verb, "destructive", []string{fmt.Sprintf("检测到缺少 WHERE 条件的 %s 语句", verb)}
		}
		return verb, "write", []string{fmt.Sprintf("包含数据写入语句（%s）", verb)}
	}
	if sqlWriteVerbs[verb] {
		return verb, "write", []string{fmt.Sprintf("包含写入或会话变更语句（%s）", verb)}
	}
	if sqlReadVerbs[verb] {
		if verb == "SELECT" {
			if sqlHasTopLevelWord(rest, "INTO") {
				return verb, "write", []string{"SELECT ... INTO 会创建或写入目标表"}
			}
			if sqlHasRowLockClause(rest) {
				return verb, "write", []string{"SELECT 包含行锁子句（FOR UPDATE / FOR SHARE）"}
			}
		}
		return verb, "read_only", nil
	}
	if verb == "EXPLAIN" {
		if sqlContainsAnyWord(rest, "ANALYZE", "ANALYSE") {
			if sqlContainsAnyWord(rest, "DROP", "TRUNCATE", "ALTER", "CREATE", "GRANT", "REVOKE") {
				return verb, "destructive", []string{"EXPLAIN ANALYZE 会实际执行内部语句"}
			}
			return verb, "write", []string{"EXPLAIN ANALYZE 会实际执行内部语句"}
		}
		if sqlContainsAnyWord(rest, "INSERT", "UPDATE", "DELETE", "MERGE", "DROP", "TRUNCATE", "ALTER", "CREATE") {
			return verb, "write", []string{"EXPLAIN 目标包含写入或 DDL 语句"}
		}
		return verb, "read_only", nil
	}
	if verb == "WITH" {
		if sqlContainsAnyWord(rest, "DROP", "TRUNCATE", "ALTER", "CREATE", "GRANT", "REVOKE") {
			return verb, "destructive", []string{"WITH 语句包含高危 DDL/权限变更"}
		}
		if sqlContainsAnyWord(rest, "INSERT", "UPDATE", "DELETE", "MERGE", "REPLACE", "INTO") {
			return verb, "write", []string{"WITH 语句包含数据写入子句"}
		}
		if sqlHasRowLockClause(rest) {
			return verb, "write", []string{"WITH 查询包含行锁子句（FOR UPDATE / FOR SHARE）"}
		}
		if sqlContainsAnyWord(rest, "SELECT", "VALUES", "TABLE") {
			return verb, "read_only", nil
		}
		return verb, "write", []string{"无法确认 WITH 语句为纯只读查询"}
	}
	return verb, "write", []string{fmt.Sprintf("未归类为只读的语句（%s）", verb)}
}

// ClassifySQL performs fail-closed SQL risk classification matching sqlSafety.ts & sqlguard.go 1:1.
func ClassifySQL(sql string) api.DBXSQLClassification {
	stmts := splitSQLStatements(sql)
	if len(stmts) == 0 {
		return api.DBXSQLClassification{
			RiskLevel:       "write",
			StatementCount:  0,
			Warnings:        []string{"SQL 内容为空"},
			ReadOnlyAllowed: false,
		}
	}
	overall := "read_only"
	primaryVerb := ""
	var warnings []string
	seen := make(map[string]bool)
	addWarn := func(msg string) {
		if msg != "" && !seen[msg] {
			seen[msg] = true
			warnings = append(warnings, msg)
		}
	}
	promote := func(next string) {
		if next == "destructive" {
			overall = "destructive"
		} else if next == "write" && overall == "read_only" {
			overall = "write"
		}
	}
	if len(stmts) > 1 {
		addWarn(fmt.Sprintf("多语句脚本（共 %d 条语句）", len(stmts)))
	}
	for idx, st := range stmts {
		verb, risk, ws := classifySingleSQLStmt(st)
		if idx == 0 {
			primaryVerb = verb
		}
		promote(risk)
		for _, w := range ws {
			addWarn(w)
		}
	}
	return api.DBXSQLClassification{
		RiskLevel:       overall,
		StatementCount:  len(stmts),
		PrimaryVerb:     primaryVerb,
		Warnings:        warnings,
		ReadOnlyAllowed: overall == "read_only" && len(stmts) == 1,
	}
}

// RequiresSQLConfirmation reports whether sql must obtain explicit user confirmation
// prior to execution (any write/DDL/transaction/multi-statement query).
func RequiresSQLConfirmation(sql string) bool {
	return !ClassifySQL(sql).ReadOnlyAllowed
}

// --- SQL Result Formatters (CSV / JSON / Markdown) ---

// FormatCellDisplay formats a single DBX result cell for compact UI or Markdown display.
func FormatCellDisplay(val any, maxRunes int) string {
	if val == nil {
		return "NULL"
	}
	var text string
	switch v := val.(type) {
	case string:
		text = v
	case float64:
		if v == float64(int64(v)) {
			text = strconv.FormatInt(int64(v), 10)
		} else {
			text = strconv.FormatFloat(v, 'f', -1, 64)
		}
	case int:
		text = strconv.Itoa(v)
	case int64:
		text = strconv.FormatInt(v, 10)
	case bool:
		text = strconv.FormatBool(v)
	default:
		if b, err := json.Marshal(v); err == nil {
			text = string(b)
		} else {
			text = fmt.Sprint(v)
		}
	}
	single := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", " ↵ "), "\n", " ↵ ")
	if maxRunes > 0 {
		rs := []rune(single)
		if len(rs) > maxRunes {
			return string(rs[:maxRunes]) + "…"
		}
	}
	return single
}

func formatCellRaw(val any) string {
	if val == nil {
		return ""
	}
	switch v := val.(type) {
	case string:
		return v
	case float64:
		if v == float64(int64(v)) {
			return strconv.FormatInt(int64(v), 10)
		}
		return strconv.FormatFloat(v, 'f', -1, 64)
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case bool:
		return strconv.FormatBool(v)
	default:
		if b, err := json.Marshal(v); err == nil {
			return string(b)
		}
		return fmt.Sprint(v)
	}
}

// FormatSQLResultCSV renders one statement's tabular output as RFC 4180 CSV.
func FormatSQLResultCSV(res api.DBXExecResult, stmtIdx int) string {
	if len(res.Results) == 0 {
		return ""
	}
	if stmtIdx < 0 || stmtIdx >= len(res.Results) {
		stmtIdx = 0
	}
	stmt := res.Results[stmtIdx]
	var sb strings.Builder
	w := csv.NewWriter(&sb)
	if len(stmt.Columns) > 0 {
		hdr := make([]string, len(stmt.Columns))
		for i, col := range stmt.Columns {
			hdr[i] = col.Name
		}
		_ = w.Write(hdr)
		for _, row := range stmt.Rows {
			rec := make([]string, len(stmt.Columns))
			for ci := range stmt.Columns {
				if ci < len(row) {
					rec[ci] = formatCellRaw(row[ci])
				}
			}
			_ = w.Write(rec)
		}
	}
	w.Flush()
	return strings.TrimRight(sb.String(), "\n")
}

// FormatSQLResultJSON renders the execution result as clean indented JSON.
func FormatSQLResultJSON(res api.DBXExecResult) string {
	type jsonStmt struct {
		Index        int              `json:"index"`
		Columns      []string         `json:"columns,omitempty"`
		Rows         []map[string]any `json:"rows,omitempty"`
		RowCount     int              `json:"row_count"`
		AffectedRows *int64           `json:"affected_rows,omitempty"`
		ElapsedMs    int64            `json:"elapsed_ms"`
		Error        string           `json:"error,omitempty"`
	}
	stmts := make([]jsonStmt, 0, len(res.Results))
	for _, s := range res.Results {
		js := jsonStmt{
			Index:        s.Index,
			RowCount:     s.RowCount,
			AffectedRows: s.AffectedRows,
			ElapsedMs:    s.ElapsedMs,
			Error:        s.Error,
		}
		for _, col := range s.Columns {
			js.Columns = append(js.Columns, col.Name)
		}
		for _, row := range s.Rows {
			obj := make(map[string]any, len(s.Columns))
			for ci, col := range s.Columns {
				if ci < len(row) {
					obj[col.Name] = row[ci]
				} else {
					obj[col.Name] = nil
				}
			}
			js.Rows = append(js.Rows, obj)
		}
		stmts = append(stmts, js)
	}
	out, err := json.MarshalIndent(map[string]any{
		"ok":               res.OK,
		"connection_name":  res.ConnectionName,
		"database":         res.Database,
		"schema":           res.Schema,
		"is_prod":          res.IsProd,
		"total_elapsed_ms": res.TotalElapsedMs,
		"truncated":        res.Truncated,
		"error":            res.Error,
		"results":          stmts,
	}, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(out)
}

// FormatSQLResultMarkdown renders a DBX execution result as a chat-ready Markdown snippet.
func FormatSQLResultMarkdown(res api.DBXExecResult, sourceLabel, sql string) string {
	var b strings.Builder
	target := res.ConnectionName
	if target == "" {
		target = res.ConnectionID
	}
	if res.Database != "" {
		target += " · " + res.Database
	}
	if res.Schema != "" {
		target += " · " + res.Schema
	}
	if res.IsProd {
		target += " [PROD]"
	}
	status := "执行成功"
	if !res.OK || res.Error != "" {
		status = "执行失败"
	}
	fmt.Fprintf(&b, "SQL %s（`%s`，耗时 %d ms）", status, target, res.TotalElapsedMs)
	if sourceLabel != "" {
		fmt.Fprintf(&b, " · 来源：`%s`", sourceLabel)
	}
	b.WriteString("\n")
	if strings.TrimSpace(sql) != "" {
		trimmed := strings.TrimSpace(sql)
		if len([]rune(trimmed)) > 360 {
			trimmed = string([]rune(trimmed)[:360]) + "\n-- ..."
		}
		fmt.Fprintf(&b, "\n```sql\n%s\n```\n", trimmed)
	}
	if res.Error != "" {
		fmt.Fprintf(&b, "\n错误：`%s`\n", res.Error)
	}
	for idx, stmt := range res.Results {
		if len(res.Results) > 1 {
			fmt.Fprintf(&b, "\n### 语句 %d\n", idx+1)
		} else {
			b.WriteString("\n")
		}
		if stmt.Error != "" {
			fmt.Fprintf(&b, "错误：`%s`\n", stmt.Error)
			continue
		}
		if len(stmt.Columns) == 0 {
			if stmt.AffectedRows != nil {
				fmt.Fprintf(&b, "影响行数：%d（%d ms）\n", *stmt.AffectedRows, stmt.ElapsedMs)
			} else if stmt.Message != "" {
				b.WriteString(stmt.Message + "\n")
			} else {
				b.WriteString("执行成功，无返回结果集。\n")
			}
			continue
		}
		// Markdown table
		b.WriteString("|")
		for _, col := range stmt.Columns {
			fmt.Fprintf(&b, " %s |", strings.ReplaceAll(col.Name, "|", `\|`))
		}
		b.WriteString("\n|")
		for range stmt.Columns {
			b.WriteString(" --- |")
		}
		b.WriteString("\n")
		limit := len(stmt.Rows)
		if limit > 30 {
			limit = 30
		}
		for _, row := range stmt.Rows[:limit] {
			b.WriteString("|")
			for ci := range stmt.Columns {
				var cell any
				if ci < len(row) {
					cell = row[ci]
				}
				fmt.Fprintf(&b, " %s |", strings.ReplaceAll(FormatCellDisplay(cell, 100), "|", `\|`))
			}
			b.WriteString("\n")
		}
		if len(stmt.Rows) > limit {
			fmt.Fprintf(&b, "\n_（仅展示前 %d / %d 行）_\n", limit, len(stmt.Rows))
		}
	}
	return strings.TrimSpace(b.String())
}

func buildSQLSnippetFilename(sql, hash string) string {
	cleaned := strings.TrimSpace(sql)
	if m := reSQLTableExtract.FindStringSubmatch(cleaned); len(m) == 3 {
		verb := strings.ToLower(m[1])
		target := strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '.' || r == '-' {
				return r
			}
			return '_'
		}, m[2])
		if len(target) > 36 {
			target = target[:36]
		}
		return fmt.Sprintf("%s_%s.sql", verb, target)
	}
	if m := reSQLVerbOnly.FindStringSubmatch(cleaned); len(m) == 2 {
		return fmt.Sprintf("%s_%s.sql", strings.ToLower(m[1]), hash)
	}
	return fmt.Sprintf("query_%s.sql", hash)
}

func shortHashHex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:6])
}

// --- Project DBX Identity & Binding Resolution (1:1 projectDbStore.ts) ---

func ResolveProjectDBXIdentity(sess api.Session, proj api.Project, hasProj bool, agents map[string]api.Agent) projectDBXIdentity {
	ag, hasAg := agents[sess.AgentID]
	source := chatSourceKey(sess.SourceID, sess.ConnectionID, sess.AgentID, agents)
	effectiveWS := strings.TrimSpace(sess.WorktreeRootWorkspace)
	if effectiveWS == "" {
		effectiveWS = strings.TrimSpace(sess.Workspace)
	}
	if effectiveWS == "" && hasProj {
		effectiveWS = strings.TrimSpace(proj.Workspace)
	}
	var wsKey string
	if wsExact := chatWorkspaceKeyExact(effectiveWS); wsExact != "" {
		wsKey = chatConnectionScope(source, sess.ConnectionID, ag, hasAg) + "\x00" + wsExact
	}

	var projectKey string
	if hasProj && proj.ProjectID != "" && proj.ProjectID != "__no_project__" {
		if proj.ID != "" {
			projectKey = proj.ID
		} else {
			pSrc := chatSourceKey(proj.SourceID, proj.ConnectionID, proj.AgentID, agents)
			projectKey = "project:" + pSrc + "\x00" + proj.ProjectID
		}
	} else if sess.ProjectID != "" && sess.ProjectID != "__no_project__" {
		projectKey = "project:" + source + "\x00" + sess.ProjectID
	} else if wsKey != "" {
		projectKey = "workspace:" + wsKey
	} else {
		projectKey = "unmarked:" + source
	}

	label := projectLabelFor(sess, proj)
	return projectDBXIdentity{
		ProjectKey:   projectKey,
		WorkspaceKey: wsKey,
		ProjectLabel: label,
	}
}

func resolveDBXTargets(rt *linkageRuntime, snap viewSnapshot) (targets []api.DBXProjectTarget, active *api.DBXProjectTarget, fromBinding bool) {
	id := ResolveProjectDBXIdentity(snap.Session, snap.Project, snap.HasProject, snap.Agents)

	rt.mu.RLock()
	bindings := append([]api.DBXProjectBinding(nil), rt.dbxBindings...)
	conns := append([]api.DBXConnection(nil), rt.dbxConnections...)
	overrideID := rt.dbxTargetOverride[snap.SessionKey]
	rt.mu.RUnlock()

	var matched *api.DBXProjectBinding
	for i := range bindings {
		if bindings[i].ProjectKey == id.ProjectKey {
			matched = &bindings[i]
			break
		}
	}
	if matched == nil && id.WorkspaceKey != "" {
		for i := range bindings {
			if bindings[i].WorkspaceKey != "" && strings.EqualFold(bindings[i].WorkspaceKey, id.WorkspaceKey) {
				matched = &bindings[i]
				break
			}
		}
	}

	if matched != nil && len(matched.Targets) > 0 {
		targets = append([]api.DBXProjectTarget(nil), matched.Targets...)
		fromBinding = true
	} else if len(conns) > 0 {
		// Fallback to live DBX connections when no project binding exists yet.
		targets = make([]api.DBXProjectTarget, 0, len(conns))
		for i, conn := range conns {
			t := api.DBXProjectTarget{
				ID:             fmt.Sprintf("conn::%s::%s", conn.ID, conn.Database),
				ConnectionID:   conn.ID,
				ConnectionName: conn.Name,
				DBType:         conn.DBType,
				Database:       conn.Database,
				Schema:         conn.Schema,
				IsProd:         conn.IsDatabaseProd(conn.Database),
				IsDefault:      i == 0,
			}
			if t.ConnectionName == "" {
				t.ConnectionName = conn.ID
			}
			targets = append(targets, t)
		}
	}

	if len(targets) == 0 {
		return nil, nil, fromBinding
	}
	if overrideID != "" {
		for i := range targets {
			if targets[i].ID == overrideID {
				cp := targets[i]
				return targets, &cp, fromBinding
			}
		}
	}
	for i := range targets {
		if targets[i].IsDefault {
			cp := targets[i]
			return targets, &cp, fromBinding
		}
	}
	cp := targets[0]
	return targets, &cp, fromBinding
}

func (v *View) ensureDBXHydrated(rt *linkageRuntime, force bool) {
	if v.client == nil {
		return
	}
	rt.mu.Lock()
	if rt.dbxLoading {
		rt.mu.Unlock()
		return
	}
	if !force && rt.dbxHydrated && time.Since(rt.dbxFetchedAt) < 45*time.Second {
		rt.mu.Unlock()
		return
	}
	rt.dbxLoading = true
	rt.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		bindings, bindErr := v.client.GetDBXProjectBindings(ctx)
		conns, connErr := v.client.ListDBXExecConnections(ctx)

		rt.mu.Lock()
		rt.dbxLoading = false
		rt.dbxHydrated = true
		rt.dbxFetchedAt = time.Now()
		if bindErr == nil {
			rt.dbxBindings = bindings
		}
		if connErr == nil {
			rt.dbxConnections = conns
			rt.dbxLastErr = ""
		} else if bindErr != nil {
			rt.dbxLastErr = connErr.Error()
		}
		rt.mu.Unlock()
		v.invalidate()
	}()
}

func (v *View) triggerDBXSQLRun(
	rt *linkageRuntime,
	snap viewSnapshot,
	runKey, sqlText, sourceKind, sourceLabel, sourcePath string,
	target *api.DBXProjectTarget,
	confirmed bool,
) {
	cleanSQL := strings.TrimSpace(strings.ReplaceAll(sqlText, "\r\n", "\n"))
	if cleanSQL == "" {
		v.store.PushToast("SQL 内容为空", state.ToastWarning, 2500*time.Millisecond)
		v.invalidate()
		return
	}
	if target == nil {
		v.ensureDBXHydrated(rt, true)
		rt.mu.Lock()
		rt.dbxSelectorOpenKey = runKey
		rt.mu.Unlock()
		v.store.PushToast("请先选择或关联 DBX 目标数据库", state.ToastInfo, 2500*time.Millisecond)
		v.invalidate()
		return
	}
	if !confirmed && RequiresSQLConfirmation(cleanSQL) {
		cls := ClassifySQL(cleanSQL)
		detail := "该 SQL 包含事务控制、写入、DDL 或多条语句，请核对目标数据库后确认执行。"
		if target.IsProd {
			detail = "当前目标标记为 PROD 生产环境，且包含写入/DDL 语句，请仔细核对后再确认执行！"
		}
		rt.mu.Lock()
		rt.dbxPendingConfirm[runKey] = &sqlConfirmState{
			RunKey:         runKey,
			SourceKind:     sourceKind,
			SourceLabel:    sourceLabel,
			SourcePath:     sourcePath,
			SQL:            cleanSQL,
			Target:         *target,
			Classification: cls,
			Detail:         detail,
		}
		rt.mu.Unlock()
		v.invalidate()
		return
	}

	if v.client == nil {
		v.store.PushToast("离线模式下无法连接 DBX 执行 SQL", state.ToastWarning, 2500*time.Millisecond)
		v.invalidate()
		return
	}

	// Abort any previous in-flight execution for the same runKey.
	rt.mu.Lock()
	if prev := rt.dbxRuns[runKey]; prev != nil && prev.CancelFn != nil {
		prev.CancelFn()
	}
	delete(rt.dbxPendingConfirm, runKey)
	queryID := fmt.Sprintf("dbxq-%d-%d", time.Now().UnixMilli(), dbxQuerySeq.Add(1))
	ctx, cancel := context.WithTimeout(context.Background(), (dbxDefaultTimeoutSec+10)*time.Second)
	run := &sqlRunState{
		ID:          runKey,
		QueryID:     queryID,
		SourceKind:  sourceKind,
		SourceLabel: sourceLabel,
		SourcePath:  sourcePath,
		SQL:         cleanSQL,
		Target:      *target,
		Running:     true,
		StartedAt:   time.Now(),
		CancelFn:    cancel,
	}
	rt.dbxRuns[runKey] = run
	rt.mu.Unlock()
	v.invalidate()

	id := ResolveProjectDBXIdentity(snap.Session, snap.Project, snap.HasProject, snap.Agents)
	req := api.DBXExecRequest{
		ConnectionID: target.ConnectionID,
		Database:     target.Database,
		Schema:       target.Schema,
		SQL:          cleanSQL,
		SourceKind:   sourceKind,
		SourceName:   sourceLabel,
		ProjectKey:   id.ProjectKey,
		WorkspaceKey: id.WorkspaceKey,
		SessionID:    snap.Session.ID,
		Confirmed:    confirmed,
		MaxRows:      dbxDefaultMaxRows,
		TimeoutSecs:  dbxDefaultTimeoutSec,
		QueryID:      queryID,
	}
	if req.SourceName == "" {
		req.SourceName = sourcePath
	}

	go func() {
		defer cancel()
		res, err := v.client.ExecuteDBXSQL(ctx, req)

		rt.mu.Lock()
		cur := rt.dbxRuns[runKey]
		if cur == nil || cur.QueryID != queryID {
			rt.mu.Unlock()
			return
		}
		cur.Running = false
		cur.CancelFn = nil

		if err != nil {
			if errors.Is(err, context.Canceled) {
				cur.Err = "已取消查询"
				rt.mu.Unlock()
				v.invalidate()
				return
			}
			var confirmErr *api.DBXConfirmRequiredError
			if errors.As(err, &confirmErr) {
				delete(rt.dbxRuns, runKey)
				tCopy := *target
				if confirmErr.IsProd {
					tCopy.IsProd = true
				}
				cls := confirmErr.Classification
				if cls.RiskLevel == "" {
					cls = ClassifySQL(cleanSQL)
				}
				rt.dbxPendingConfirm[runKey] = &sqlConfirmState{
					RunKey:         runKey,
					SourceKind:     sourceKind,
					SourceLabel:    sourceLabel,
					SourcePath:     sourcePath,
					SQL:            cleanSQL,
					Target:         tCopy,
					Classification: cls,
					Detail:         confirmErr.Error(),
				}
				rt.mu.Unlock()
				v.invalidate()
				return
			}
			cur.Err = err.Error()
			if sourceKind == "file" {
				rt.dbxFileStatus[runKey] = "err"
			}
			rt.mu.Unlock()
			v.invalidate()
			return
		}

		resCopy := res
		cur.Result = &resCopy
		cur.Err = ""
		if !resCopy.OK && resCopy.Error != "" {
			cur.Err = resCopy.Error
		}
		if sourceKind == "file" {
			if resCopy.OK && resCopy.Error == "" {
				rt.dbxFileStatus[runKey] = "ok"
			} else {
				rt.dbxFileStatus[runKey] = "err"
			}
		}
		rt.mu.Unlock()
		v.invalidate()
	}()
}

func (v *View) cancelDBXSQLRun(rt *linkageRuntime, runKey string) {
	rt.mu.Lock()
	run := rt.dbxRuns[runKey]
	if run == nil {
		rt.mu.Unlock()
		return
	}
	qid := run.QueryID
	cancelFn := run.CancelFn
	run.Running = false
	run.CancelFn = nil
	run.Err = "已取消查询"
	rt.mu.Unlock()

	if cancelFn != nil {
		cancelFn()
	}
	if v.client != nil && qid != "" {
		go func(id string) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = v.client.CancelDBXSQL(ctx, id)
		}(qid)
	}
	v.store.PushToast("已发送取消 SQL 查询请求", state.ToastInfo, 2*time.Second)
	v.invalidate()
}

func (v *View) triggerDBXSQLFileRun(rt *linkageRuntime, snap viewSnapshot, filePath, displayPath string) {
	cleanPath, _, _ := parseLocalFileHrefWithLine(filePath)
	if cleanPath == "" {
		cleanPath = strings.TrimSpace(filePath)
	}
	fullPath := resolveInlinePathWithWorkspace(cleanPath, snap.Session.Workspace)
	runKey := "file:" + normalizePathKey(fullPath)
	_, active, _ := resolveDBXTargets(rt, snap)
	if active == nil {
		v.ensureDBXHydrated(rt, true)
		rt.mu.Lock()
		rt.dbxSelectorOpenKey = runKey
		rt.mu.Unlock()
		v.store.PushToast("请先选择或关联 DBX 目标数据库", state.ToastInfo, 2500*time.Millisecond)
		v.invalidate()
		return
	}
	if v.client == nil {
		v.store.PushToast("离线模式下无法读取 SQL 文件", state.ToastWarning, 2500*time.Millisecond)
		v.invalidate()
		return
	}
	label := strings.TrimSpace(displayPath)
	if label == "" {
		label = baseNameOfPath(fullPath)
	}
	targetCopy := *active
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		sqlText, err := v.client.ReadFile(ctx, fullPath, snap.Session.ID, snap.Session.ConnectionID)
		if err != nil {
			rt.mu.Lock()
			rt.dbxRuns[runKey] = &sqlRunState{
				ID:          runKey,
				SourceKind:  "file",
				SourceLabel: label,
				SourcePath:  fullPath,
				Target:      targetCopy,
				Err:         "读取 SQL 文件失败：" + err.Error(),
				StartedAt:   time.Now(),
			}
			rt.dbxFileStatus[runKey] = "err"
			rt.mu.Unlock()
			v.invalidate()
			return
		}
		v.triggerDBXSQLRun(rt, snap, runKey, sqlText, "file", label, fullPath, &targetCopy, false)
	}()
}

func (v *View) openSQLInDBX(c *ui.Context, title, sqlText string) {
	t := strings.TrimSpace(title)
	if t == "" {
		t = buildSQLSnippetFilename(sqlText, shortHashHex(sqlText))
	}
	if strings.TrimSpace(sqlText) != "" {
		writeLinkageClipboard(c, linkagesFor(v), sqlText)
	}
	v.store.Update(func(st *state.State) {
		st.Sidecar.SelectedFilePath = dbxSQLHandoffPrefix + t
		st.Sidecar.SelectedFileContent = strings.TrimSpace(sqlText)
	})
	v.openSidecar(sidecarTabDBX)
	v.store.PushToast("已在右侧 DBX 打开（SQL 已复制）", state.ToastInfo, 2200*time.Millisecond)
}

func (v *View) bindDBXTargetToProject(rt *linkageRuntime, snap viewSnapshot, target api.DBXProjectTarget) {
	if v.client == nil {
		return
	}
	id := ResolveProjectDBXIdentity(snap.Session, snap.Project, snap.HasProject, snap.Agents)
	target.IsDefault = true
	binding := api.DBXProjectBinding{
		ProjectKey:   id.ProjectKey,
		WorkspaceKey: id.WorkspaceKey,
		ProjectLabel: id.ProjectLabel,
		Targets:      []api.DBXProjectTarget{target},
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, all, err := v.client.SaveDBXProjectBinding(ctx, binding)
		if err != nil {
			v.store.PushToast("保存项目数据库绑定失败："+err.Error(), state.ToastError, 3*time.Second)
			v.invalidate()
			return
		}
		rt.mu.Lock()
		rt.dbxBindings = all
		rt.dbxTargetOverride[snap.SessionKey] = target.ID
		rt.dbxSelectorOpenKey = ""
		rt.mu.Unlock()
		v.store.PushToast("已将 "+target.FormatLabel()+" 设为项目默认数据库", state.ToastSuccess, 2500*time.Millisecond)
		v.invalidate()
	}()
}

// --- Bastion SSH Hydration & Execution ---

func (v *View) ensureBastionHydrated(rt *linkageRuntime) {
	if v.client == nil || !v.store.IsPluginEnabled("bastion-ssh") {
		return
	}
	rt.mu.Lock()
	if rt.bastionLoading || (rt.bastionHydrated && time.Since(rt.bastionFetchedAt) < 20*time.Second) {
		rt.mu.Unlock()
		return
	}
	rt.bastionLoading = true
	rt.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		sessions, err := v.client.ListBastionSessions(ctx)
		rt.mu.Lock()
		rt.bastionLoading = false
		rt.bastionHydrated = true
		rt.bastionFetchedAt = time.Now()
		if err == nil {
			rt.bastionSessions = sessions
		}
		rt.mu.Unlock()
		v.invalidate()
	}()
}

func resolveBastionSessionsForChat(rt *linkageRuntime, snap viewSnapshot) []api.BastionSessionSummary {
	rt.mu.RLock()
	all := append([]api.BastionSessionSummary(nil), rt.bastionSessions...)
	rt.mu.RUnlock()

	var bound, fallback []api.BastionSessionSummary
	for _, s := range all {
		if !strings.EqualFold(strings.TrimSpace(s.State), "connected") {
			continue
		}
		if s.BoundSessionID != "" && s.BoundSessionID == snap.Session.ID &&
			(s.BoundAgentID == "" || snap.Session.AgentID == "" || s.BoundAgentID == snap.Session.AgentID) {
			bound = append(bound, s)
		} else {
			fallback = append(fallback, s)
		}
	}
	if len(bound) > 0 {
		return bound
	}
	return fallback
}

func (v *View) triggerBastionShellRun(rt *linkageRuntime, blockKey string, sess api.BastionSessionSummary, rawCode string, confirmed bool) {
	cmd := StripShellPromptPrefix(rawCode)
	if cmd == "" {
		return
	}
	if !confirmed && IsDangerousShellCommand(cmd) {
		rt.mu.Lock()
		rt.bastionPendingConfirm[blockKey] = &bastionConfirmState{
			BlockKey:     blockKey,
			SessionID:    sess.ID,
			SessionTitle: sess.Title,
			Host:         sess.Host,
			Port:         sess.Port,
			Username:     sess.Username,
			Command:      cmd,
		}
		rt.mu.Unlock()
		v.invalidate()
		return
	}
	if v.client == nil {
		v.store.PushToast("离线模式下无法连接 SSH 桥接终端", state.ToastWarning, 2500*time.Millisecond)
		v.invalidate()
		return
	}
	rt.mu.Lock()
	delete(rt.bastionPendingConfirm, blockKey)
	rt.bastionRuns[blockKey] = &bastionRunState{
		BlockKey:     blockKey,
		SessionID:    sess.ID,
		SessionTitle: sess.Title,
		Command:      cmd,
		Running:      true,
	}
	rt.mu.Unlock()
	v.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		res, err := v.client.ExecBastionCommand(ctx, sess.ID, api.BastionExecRequest{
			Command: cmd,
		})
		rt.mu.Lock()
		run := rt.bastionRuns[blockKey]
		if run != nil {
			run.Running = false
			if err != nil {
				run.Err = err.Error()
			} else {
				cp := res
				run.Result = &cp
				run.Err = ""
			}
		}
		rt.mu.Unlock()
		v.invalidate()
	}()
}

func (v *View) fillBastionTerminal(c *ui.Context, sess api.BastionSessionSummary, rawCode string) {
	cmd := StripShellPromptPrefix(rawCode)
	if cmd == "" {
		return
	}
	v.openSidecar(sidecarTabBastion)
	if v.client == nil {
		writeLinkageClipboard(c, linkagesFor(v), cmd)
		v.store.PushToast("已打开 SSH 桥接并复制命令", state.ToastInfo, 2200*time.Millisecond)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		noEnter := false
		_, err := v.client.ExecBastionCommand(ctx, sess.ID, api.BastionExecRequest{
			Command:   cmd,
			Raw:       true,
			SendEnter: &noEnter,
		})
		if err != nil {
			v.store.PushToast("填入终端失败："+err.Error(), state.ToastWarning, 3*time.Second)
		} else {
			v.store.PushToast("已填入「"+sess.Title+"」终端（未自动回车）", state.ToastSuccess, 2400*time.Millisecond)
		}
		v.invalidate()
	}()
}

// --- Navigation & Composer Quote Helpers ---

func (v *View) appendQuoteToComposer(c *ui.Context, text string) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return
	}
	v.store.Update(func(st *state.State) {
		if strings.TrimSpace(st.Composer.Input) == "" {
			st.Composer.Input = trimmed + "\n"
		} else {
			st.Composer.Input = strings.TrimRight(st.Composer.Input, "\n") + "\n\n" + trimmed + "\n"
		}
	})
	if c != nil {
		v.composerInputHandle.Focus(c)
	}
	v.store.PushToast("已引用到输入框", state.ToastInfo, 2*time.Second)
	v.invalidate()
}

func (v *View) sendTextDirectlyToSession(text string) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return
	}
	v.store.Update(func(st *state.State) {
		st.Composer.Input = trimmed
	})
	v.submitComposer(false)
}

func (v *View) openInlineArtifactInSidecar(kind, title, code string) {
	v.store.Update(func(st *state.State) {
		st.Sidecar.SelectedFilePath = inlinePreviewPrefix + strings.ToLower(strings.TrimSpace(kind)) + ":" + strings.TrimSpace(title)
		st.Sidecar.SelectedFileContent = code
	})
	v.openSidecar(state.SidecarPreview)
}

func (v *View) navigateToNoosphere(realmID, subTab string) {
	if strings.TrimSpace(realmID) != "" {
		v.store.Update(func(st *state.State) {
			st.Noosphere.ActiveRealmID = strings.TrimSpace(realmID)
		})
	}
	if strings.TrimSpace(subTab) == "" {
		subTab = state.NoosphereTabPulse
	}
	v.store.Navigate(state.RouteNoosphere, subTab)
	v.invalidate()
}

func (v *View) handleInAppLink(dest string) bool {
	trimmed := strings.TrimSpace(dest)
	lower := strings.ToLower(trimmed)
	switch {
	case strings.HasPrefix(lower, "/noosphere"):
		subTab := state.NoosphereTabPulse
		realm := ""
		if u, err := url.Parse(trimmed); err == nil {
			if tb := strings.TrimSpace(u.Query().Get("tab")); tb != "" {
				subTab = tb
			}
			realm = strings.TrimSpace(u.Query().Get("realm"))
		}
		v.navigateToNoosphere(realm, subTab)
		return true
	case strings.HasPrefix(lower, "/meetings"):
		v.store.Navigate(state.RouteMeetings, "")
		v.invalidate()
		return true
	case strings.HasPrefix(lower, "/inbox"), strings.HasPrefix(lower, "/todos"):
		v.store.Navigate(state.RouteInbox, "")
		v.invalidate()
		return true
	case strings.HasPrefix(lower, "/ops/dbx"):
		v.openSidecar(sidecarTabDBX)
		return true
	case strings.HasPrefix(lower, "/ops/gitlab"):
		v.openSidecar(sidecarTabGitLab)
		return true
	case strings.HasPrefix(lower, "/ops/bastion"):
		v.openSidecar(sidecarTabBastion)
		return true
	}
	return false
}

func isGitLabCIURL(raw string) bool {
	return reGitLabPipeline.MatchString(raw) || reGitLabJob.MatchString(raw) || reGitLabMR.MatchString(raw)
}

// looksLikeInlineCodeFileRef mirrors MarkdownContent.tsx looksLikeBacktickedFilePath
// (allowing POSIX/Windows/relative paths + #L10/:42 while rejecting shell commands).
func looksLikeInlineCodeFileRef(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) < 3 || len(trimmed) > 220 || strings.ContainsAny(trimmed, "\r\n\"'<>|") {
		return false
	}
	if reShellCmdPrefix.MatchString(trimmed) || reShellSyntax.MatchString(trimmed) {
		return false
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
		return false
	}
	clean, _, _ := parseLocalFileHrefWithLine(trimmed)
	if clean == "" {
		return false
	}
	// Reject commands with whitespace before the first slash.
	if slashIdx := strings.IndexAny(clean, `/\`); slashIdx >= 0 {
		if spaceIdx := strings.IndexAny(clean, " \t"); spaceIdx >= 0 && spaceIdx < slashIdx {
			return false
		}
	} else if strings.ContainsAny(clean, " \t") {
		return false
	}
	if isDrawioOrExcalidrawFile(clean) || IsSQLFilePath(clean) {
		return true
	}
	ext := fileExtLower(clean)
	if ext == "" {
		return false
	}
	switch ext {
	case ".go", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".css", ".scss", ".less",
		".html", ".htm", ".json", ".md", ".mdx", ".markdown", ".py", ".rs", ".c", ".cpp",
		".h", ".hpp", ".java", ".kt", ".swift", ".cs", ".rb", ".php", ".sh", ".bash",
		".zsh", ".ps1", ".yaml", ".yml", ".toml", ".ini", ".env", ".txt", ".log", ".xml",
		".proto", ".graphql", ".vue", ".svelte", ".tf", ".pdf", ".docx", ".doc", ".xlsx",
		".xls", ".pptx", ".ppt", ".csv", ".tsv", ".mp4", ".mov", ".webm", ".mkv", ".mp3",
		".wav", ".m4a", ".png", ".jpg", ".jpeg", ".webp", ".gif", ".svg", ".glb", ".gltf",
		".obj", ".stl", ".mmd", ".mermaid", ".diff", ".patch":
		return true
	default:
		return strings.ContainsAny(clean, `/\`) && len(ext) <= 8
	}
}

// --- Markdown Options Linkage Wiring (1-line hook called from ensureMarkdownOptions) ---

// configureMarkdownLinkages wires DBX SQL / Bastion SSH / Mermaid / Artifact / Diff
// code block linkages, exact-line file link navigation, and rich LinkMenu actions into v.mdOpts.
func (v *View) configureMarkdownLinkages() {
	v.mdOpts.CodeLink = func(code string) (string, bool) {
		trimmed := strings.TrimSpace(code)
		if looksLikeInlineCodeFileRef(trimmed) {
			return "file:" + trimmed, true
		}
		return "", false
	}

	v.mdOpts.OnLink = func(dest string) {
		if !isSafeMarkdownLinkURL(dest) {
			return
		}
		if v.handleInAppLink(dest) {
			return
		}
		trimmed := strings.TrimSpace(dest)
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
			go func(u string) {
				_ = mygo.Shell.OpenExternal(u)
			}(trimmed)
			return
		}
		cleanPath, line, endLine := parseLocalFileHrefWithLine(trimmed)
		if cleanPath == "" {
			v.openSidecar(state.SidecarFiles)
			return
		}
		curSnap := v.snapshot()
		if isInlineImagePath(cleanPath) {
			fullPath := resolveInlinePathWithWorkspace(cleanPath, curSnap.Session.Workspace)
			cacheKey := "file:" + normalizeComparableImageKey(fullPath)
			rawURL := buildFilesRawAPIURL(fullPath, curSnap.Session.ID, curSnap.Session.ConnectionID)
			if v.client != nil {
				rawURL = v.client.ResolveURL(rawURL)
			}
			raw := v.cachedBytesFor(cacheKey, rawURL)
			if len(raw) == 0 && v.client == nil && filepath.IsAbs(fullPath) {
				raw, _ = os.ReadFile(fullPath)
			}
			if v.cb.OnOpenLightbox != nil || v.store != nil {
				v.openLightbox([]state.LightboxImage{{
					URL:     rawURL,
					Name:    filepath.Base(strings.ReplaceAll(fullPath, `\`, "/")),
					Caption: fullPath,
					Bytes:   raw,
				}}, 0)
				return
			}
			v.openSidecarForPathAtLine(fullPath, 0, 0)
			return
		}
		v.openSidecarForPathAtLine(cleanPath, line, endLine)
	}

	v.mdOpts.LinkMenu = func(m *ui.Menu, dest string) {
		if !isSafeMarkdownLinkURL(dest) {
			m.EditItems()
			return
		}
		trimmed := strings.TrimSpace(dest)
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
			if isGitLabCIURL(trimmed) && v.store.IsPluginEnabled("gitlab-ci-viewer") {
				if m.Item("在侧栏 GitLab CI 打开").Chosen() {
					v.openSidecar(sidecarTabGitLab)
				}
			}
			if m.Item("在默认浏览器中打开").Chosen() {
				go func(u string) { _ = mygo.Shell.OpenExternal(u) }(trimmed)
			}
			if m.Item("复制链接").Chosen() {
				writeLinkageClipboard(nil, linkagesFor(v), trimmed)
				v.store.PushToast("已复制链接", state.ToastSuccess, 2*time.Second)
			}
			m.EditItems()
			return
		}
		cleanPath, line, endLine := parseLocalFileHrefWithLine(trimmed)
		if cleanPath != "" {
			curSnap := v.snapshot()
			fullPath := resolveInlinePathWithWorkspace(cleanPath, curSnap.Session.Workspace)
			if IsSQLFilePath(fullPath) && v.store.IsPluginEnabled("dbx-viewer") {
				if m.Item("原地执行 SQL").Chosen() {
					rt := linkagesFor(v)
					v.triggerDBXSQLFileRun(rt, curSnap, fullPath, cleanPath)
				}
				if m.Item("在 DBX 数据库工具中打开").Chosen() {
					v.openSQLInDBX(nil, baseNameOfPath(fullPath), "-- 文件："+fullPath)
				}
			}
			meta := classifyFileChip(baseNameOfPath(fullPath), "")
			if meta.SidecarTab == state.SidecarPreview {
				if m.Item("在侧栏预览打开").Chosen() {
					v.openSidecarForPathAtLine(fullPath, 0, 0)
				}
			}
			if m.Item("在右侧代码编辑器打开").Chosen() {
				if line > 0 {
					sidecar.QueuePendingLineJump(cleanPath, line, endLine)
					if fullPath != "" && fullPath != cleanPath {
						sidecar.QueuePendingLineJump(fullPath, line, endLine)
					}
				}
				v.store.Update(func(st *state.State) {
					st.Sidecar.SelectedFilePath = cleanPath
				})
				v.openSidecar(state.SidecarFiles)
			}
			if m.Item("用系统默认应用打开").Chosen() {
				go func(fp string) {
					if err := openPathFunc(fp); err != nil {
						v.store.PushToast("打开失败："+err.Error(), state.ToastWarning, 3*time.Second)
						v.invalidate()
					}
				}(fullPath)
			}
			if m.Item("复制文件路径").Chosen() {
				writeLinkageClipboard(nil, linkagesFor(v), fullPath)
				v.store.PushToast("已复制路径", state.ToastSuccess, 2*time.Second)
			}
		}
		m.EditItems()
	}

	v.mdOpts.CodeBlock = func(c *ui.Context, b *markdown.CodeBlockView) {
		v.renderMarkdownCodeBlock(c, b)
	}
}

// --- Braun ET66 Enhanced Code Block Renderer (SQL / Bastion / Mermaid / Artifacts / Diff) ---

func (v *View) renderMarkdownCodeBlock(c *ui.Context, b *markdown.CodeBlockView) {
	if b == nil {
		return
	}
	code := b.Code()
	lang := strings.ToLower(strings.TrimSpace(b.Language))
	p := theme.For(v.mdDark)
	snap := v.snapshot()
	rt := linkagesFor(v)
	rt.rememberServices(c)
	blockHash := shortHashHex(lang + "\x00" + code)
	blockKey := fmt.Sprintf("cb-%s-%d", blockHash, b.Index)

	// 1. Mermaid diagram block gets its own Braun Diagram Card (preview summary + source toggle + Sidecar preview).
	if IsMermaidBlock(lang, code) && !b.Open {
		v.renderMermaidCodeCard(c, p, rt, blockKey, code, b)
		return
	}

	isSQL := IsSQLLanguage(lang) && v.store.IsPluginEnabled("dbx-viewer")
	isShell := IsShellLanguage(lang) && v.store.IsPluginEnabled("bastion-ssh")
	artKind, artTitle, isArtifact := ArtifactBlockKind(lang, code)
	isDiff := lang == "diff" || lang == "patch"

	if isSQL && !b.Open {
		v.ensureDBXHydrated(rt, false)
	}
	if isShell && !b.Open {
		v.ensureBastionHydrated(rt)
	}

	sqlRunKey := "snippet:" + blockHash
	var sqlRun *sqlRunState
	var sqlConfirm *sqlConfirmState
	var bastionRun *bastionRunState
	var bastionConfirm *bastionConfirmState
	rt.mu.RLock()
	if r := rt.dbxRuns[sqlRunKey]; r != nil {
		cp := *r
		sqlRun = &cp
	}
	if cf := rt.dbxPendingConfirm[sqlRunKey]; cf != nil {
		cp := *cf
		sqlConfirm = &cp
	}
	sqlPickerOpen := rt.dbxSelectorOpenKey == sqlRunKey
	if br := rt.bastionRuns[blockKey]; br != nil {
		cp := *br
		bastionRun = &cp
	}
	if bc := rt.bastionPendingConfirm[blockKey]; bc != nil {
		cp := *bc
		bastionConfirm = &cp
	}
	bastionSelID := rt.bastionSelected[blockKey]
	wrapped := rt.codeWrapOverrides[blockKey]
	rt.mu.RUnlock()

	var dbxTargets []api.DBXProjectTarget
	var activeDBX *api.DBXProjectTarget
	var dbxBound bool
	if isSQL {
		dbxTargets, activeDBX, dbxBound = resolveDBXTargets(rt, snap)
	}

	var bastionSessions []api.BastionSessionSummary
	var activeBastion *api.BastionSessionSummary
	if isShell {
		bastionSessions = resolveBastionSessionsForChat(rt, snap)
		if len(bastionSessions) > 0 {
			chosen := bastionSessions[0]
			for _, bs := range bastionSessions {
				if bs.ID == bastionSelID {
					chosen = bs
					break
				}
			}
			activeBastion = &chosen
		}
	}

	langBadge := strings.ToUpper(lang)
	if langBadge == "" {
		langBadge = "CODE"
	}

	ui.Column(c.Key("code-card-"+blockKey)).
		WidthPercent(100).
		Radius(10).
		Background(p.CodeBg).
		Border(1, p.CodeBorder).
		Clip().
		Children(func() {
			// Braun ET66 Header Toolbar
			ui.Row(c.Key("code-hdr-"+blockKey)).
				WidthPercent(100).
				Padding(6, 10).
				Gap(6).
				AlignItems(ui.Center).
				Wrap().
				Background(p.CardActive).
				BorderWidth(0, 0, 1, 0).
				BorderColor(p.CodeBorder).
				Children(func() {
					// Language badge
					ui.Row(c).Gap(5).AlignItems(ui.Center).Shrink(0).Children(func() {
						if isSQL {
							svgIcon(c, "database", 12.5, p.Emerald)
						} else if isShell {
							svgIcon(c, "terminal", 12.5, p.Orange)
						} else if isArtifact {
							svgIcon(c, "eye", 12.5, p.Violet)
						} else if isDiff {
							svgIcon(c, "file-diff", 12.5, p.Amber)
						}
						ui.Text(c, langBadge).
							Font("monospace").
							FontSize(10.5).
							FontWeight(700).
							TextColor(p.Muted).
							SingleLine()
					})

					ui.Spacer(c)

					// --- DBX SQL Direct Execution Controls ---
					if isSQL {
						targetLabel := "关联数据库"
						isProd := false
						if activeDBX != nil {
							targetLabel = activeDBX.FormatLabel()
							isProd = activeDBX.IsProd
						}
						tBg, tBorder, tInk := p.CardBg, p.Border, p.Ink
						if isProd {
							tBg, tBorder, tInk = p.RedSoft, p.Red.Alpha(0.5), p.Red
						} else if sqlPickerOpen {
							tBg, tBorder, tInk = p.OrangeSoft, p.Orange, p.Orange
						}
						targetBtn := ui.Row(c.Key("sql-target-"+blockKey)).
							Height(24).
							Padding(0, 8).
							Gap(5).
							AlignItems(ui.Center).
							Radius(6).
							Background(tBg).
							Border(1, tBorder).
							Cursor(ui.CursorPointer).
							Tooltip("切换或绑定 DBX 目标数据库").
							Label("目标数据库 " + targetLabel).
							Shrink(0)
						if targetBtn.Hovered() && !isProd && !sqlPickerOpen {
							targetBtn.Background(p.CardHover).Border(1, p.BorderStrong)
						}
						targetBtn.Children(func() {
							svgIcon(c, "database", 11.5, tInk)
							ui.Text(c, targetLabel).FontSize(11).FontWeight(600).TextColor(tInk).SingleLine().MaxWidth(240).Ellipsis("…")
							if isProd {
								ui.Box(c).Padding(0.5, 4).Radius(4).Background(p.Red).Shrink(0).Children(func() {
									ui.Text(c, "PROD").Font("monospace").FontSize(9).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
								})
							}
							svgIcon(c, "chevron-down", 10.5, p.Muted)
						})
						if targetBtn.Clicked() {
							v.ensureDBXHydrated(rt, !dbxBound && len(dbxTargets) == 0)
							rt.mu.Lock()
							if rt.dbxSelectorOpenKey == sqlRunKey {
								rt.dbxSelectorOpenKey = ""
							} else {
								rt.dbxSelectorOpenKey = sqlRunKey
							}
							rt.mu.Unlock()
						}

						if sqlRun != nil && sqlRun.Running {
							cancelBtn := linkageChipBtn(c, "sql-cancel-"+blockKey, p, "stop", "取消", "取消正在执行的 SQL 查询", p.RedSoft, p.Red, p.Red)
							if cancelBtn.Clicked() {
								v.cancelDBXSQLRun(rt, sqlRunKey)
							}
						} else {
							runBg, runBorder, runInk := p.Orange, p.Orange, ui.Hex("#FFFFFF")
							if isProd {
								runBg, runBorder = p.Red, p.Red
							}
							runBtn := linkageChipBtn(c, "sql-run-"+blockKey, p, "play", "执行 SQL", "通过 DBX 原地执行此 SQL（只读一键直出，写入/DDL 自动二次确认）", runBg, runBorder, runInk)
							if runBtn.Clicked() {
								v.triggerDBXSQLRun(rt, snap, sqlRunKey, code, "snippet", buildSQLSnippetFilename(code, blockHash), "", activeDBX, false)
							}
						}

						dbxOpenBtn := linkageChipBtn(c, "sql-open-dbx-"+blockKey, p, "database", "在 DBX 打开", "在右侧 DBX 数据库工作台打开此 SQL", p.CardBg, p.Border, p.Ink)
						if dbxOpenBtn.Clicked() {
							v.openSQLInDBX(c, buildSQLSnippetFilename(code, blockHash), code)
						}
					}

					// --- Bastion SSH Shell Execution Controls ---
					if isShell {
						if activeBastion != nil {
							dangerous := IsDangerousShellCommand(StripShellPromptPrefix(code))
							if bastionRun != nil && bastionRun.Running {
								stopBtn := linkageChipBtn(c, "bastion-stop-"+blockKey, p, "stop", "停止 (Ctrl+C)", "发送 Ctrl+C 中断远程命令", p.RedSoft, p.Red, p.Red)
								if stopBtn.Clicked() && v.client != nil {
									sid := activeBastion.ID
									go func() {
										ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
										defer cancel()
										_ = v.client.InterruptBastionSession(ctx, sid)
									}()
								}
							} else {
								lbl := "执行 (" + truncateRunesEllipsis(activeBastion.Title, 18) + ")"
								bg, bd, ink := p.EmeraldSoft, p.Emerald.Alpha(0.45), p.Emerald
								if dangerous {
									lbl = "确认执行 (" + truncateRunesEllipsis(activeBastion.Title, 16) + ")"
									bg, bd, ink = p.RedSoft, p.Red.Alpha(0.5), p.Red
								}
								execBtn := linkageChipBtn(c, "bastion-exec-"+blockKey, p, "play", lbl, "在 SSH 桥接终端执行并捕获输出", bg, bd, ink)
								if execBtn.Clicked() {
									v.triggerBastionShellRun(rt, blockKey, *activeBastion, code, false)
								}
							}
							fillBtn := linkageChipBtn(c, "bastion-fill-"+blockKey, p, "terminal", "填到终端", "仅填入右侧 SSH 桥接终端输入框，不自动回车", p.CardBg, p.Border, p.Muted)
							if fillBtn.Clicked() {
								v.fillBastionTerminal(c, *activeBastion, code)
							}
						} else {
							openSSHBtn := linkageChipBtn(c, "bastion-open-"+blockKey, p, "terminal", "SSH 桥接", "打开右侧 SSH 桥接终端", p.CardBg, p.Border, p.Muted)
							if openSSHBtn.Clicked() {
								v.openSidecar(sidecarTabBastion)
							}
						}
					}

					// --- Inline Artifact Preview (HTML / SVG / Draw.io / Excalidraw) ---
					if isArtifact {
						lbl := "预览"
						if artKind == "drawio" || artKind == "excalidraw" {
							lbl = "打开编辑器"
						}
						prevBtn := linkageChipBtn(c, "art-prev-"+blockKey, p, "eye", lbl, "在右侧工作台预览/编辑 "+artTitle, p.VioletSoft, p.Violet.Alpha(0.4), p.Violet)
						if prevBtn.Clicked() {
							v.openInlineArtifactInSidecar(artKind, artTitle, code)
						}
					}

					// --- Diff / Patch Sidecar Changes ---
					if isDiff {
						chgBtn := linkageChipBtn(c, "diff-changes-"+blockKey, p, "file-diff", "工作区变更", "在右侧变更面板查看 Git Diff", p.AmberSoft, p.Amber.Alpha(0.4), p.Amber)
						if chgBtn.Clicked() {
							v.openSidecar(state.SidecarChanges)
						}
					}

					// Universal Quote-to-Composer button
					quoteBtn := linkageChipBtn(c, "cb-quote-"+blockKey, p, "chat", "引用", "引用此代码块到输入框", p.CardBg, p.Border, p.Muted)
					if quoteBtn.Clicked() {
						v.appendQuoteToComposer(c, fmt.Sprintf("```%s\n%s\n```", lang, strings.TrimSpace(code)))
					}

					// Universal Wrap toggle
					wrapLbl := "换行"
					if wrapped {
						wrapLbl = "滚动"
					}
					wrapBtn := linkageChipBtn(c, "cb-wrap-"+blockKey, p, "", wrapLbl, "切换代码换行/横向滚动", p.CardBg, p.Border, p.Muted)
					if wrapBtn.Clicked() {
						rt.mu.Lock()
						rt.codeWrapOverrides[blockKey] = !wrapped
						rt.mu.Unlock()
					}

					// Universal Copy button
					copyBtn := linkageChipBtn(c, "cb-copy-"+blockKey, p, "copy", "复制", "复制代码内容", p.CardBg, p.Border, p.Muted)
					if copyBtn.Clicked() {
						writeLinkageClipboard(c, rt, code)
						v.store.PushToast("已复制代码", state.ToastSuccess, 1800*time.Millisecond)
					}
				})

			// Inline DBX Target Selector Dropdown (when opened)
			if isSQL && sqlPickerOpen {
				v.renderDBXTargetSelectorPanel(c, p, rt, snap, sqlRunKey, dbxTargets, activeDBX, dbxBound)
			}

			// Inline SQL Write/DDL/PROD Safety Confirmation Guard
			if isSQL && sqlConfirm != nil {
				v.renderSQLConfirmBanner(c, p, rt, snap, sqlConfirm)
			}

			// Inline Bastion Dangerous Command Confirmation Guard
			if isShell && bastionConfirm != nil {
				v.renderBastionConfirmBanner(c, p, rt, bastionConfirm)
			}

			// Syntax-highlighted Code Body from MyGo markdown engine
			ui.Box(c.Key("code-body-"+blockKey)).WidthPercent(100).Padding(8, 12).Children(func() {
				b.Body(c)
			})

			// Inline DBX SQL Tabular Execution Result Card
			if isSQL && sqlRun != nil {
				v.renderInlineSQLResultCard(c, p, rt, snap, sqlRun)
			}

			// Inline Bastion SSH Output Card
			if isShell && bastionRun != nil {
				v.renderBastionResultCard(c, p, rt, bastionRun)
			}
		})
}

func linkageChipBtn(c *ui.Context, key string, p theme.Palette, iconName, label, tip string, bg, border, ink ui.Color) ui.Element {
	btn := ui.Row(c.Key(key)).
		Height(24).
		Padding(0, 7).
		Gap(4).
		AlignItems(ui.Center).
		Radius(6).
		Background(bg).
		Border(1, border).
		Cursor(ui.CursorPointer).
		Tooltip(tip).
		Label(label).
		Shrink(0)
	if btn.Hovered() && bg == p.CardBg {
		btn.Background(p.CardHover).Border(1, p.BorderStrong)
	}
	btn.Children(func() {
		if iconName != "" {
			svgIcon(c, iconName, 11.5, ink)
		}
		if label != "" {
			ui.Text(c, label).FontSize(11).FontWeight(600).TextColor(ink).SingleLine()
		}
	})
	return btn
}

func (v *View) renderDBXTargetSelectorPanel(
	c *ui.Context,
	p theme.Palette,
	rt *linkageRuntime,
	snap viewSnapshot,
	runKey string,
	targets []api.DBXProjectTarget,
	active *api.DBXProjectTarget,
	fromBinding bool,
) {
	rt.mu.RLock()
	loading := rt.dbxLoading
	lastErr := rt.dbxLastErr
	rt.mu.RUnlock()

	ui.Column(c.Key("dbx-picker-"+runKey)).
		WidthPercent(100).
		Padding(8, 10).
		Gap(6).
		Background(p.CardBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Border).
		Children(func() {
			ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Gap(6).Children(func() {
				hdr := "本项目已绑定数据库"
				if !fromBinding {
					hdr = "可用 DBX 连接（未绑定项目默认库，可直接选用或一键绑定）"
				}
				ui.Text(c, hdr).FontSize(11).FontWeight(650).TextColor(p.Muted).SingleLine().Grow(1).MinWidth(0)
				if loading {
					theme.LiveSpinner(c, p, 11)
				}
				refBtn := linkageChipBtn(c, "dbx-ref-"+runKey, p, "refresh", "刷新", "重新拉取 DBX 绑定与连接列表", p.CardBg, p.Border, p.Muted)
				if refBtn.Clicked() {
					v.ensureDBXHydrated(rt, true)
				}
				closeBtn := linkageChipBtn(c, "dbx-pick-close-"+runKey, p, "x", "", "关闭选择面板", p.CardBg, p.Border, p.Muted)
				if closeBtn.Clicked() {
					rt.mu.Lock()
					rt.dbxSelectorOpenKey = ""
					rt.mu.Unlock()
				}
			})

			if lastErr != "" {
				ui.Text(c, "连接 DBX 失败："+lastErr).FontSize(11).TextColor(p.Red).Wrap()
			}
			if len(targets) == 0 && !loading {
				ui.Text(c, "暂未检测到 DBX 数据库连接，请先在右侧「数据库」工作台配置连接后点击刷新。").FontSize(11.5).TextColor(p.Subtle).Wrap()
			}

			for idx, t := range targets {
				t := t
				isSel := active != nil && active.ID == t.ID
				rowBg := p.CardBg
				if isSel {
					rowBg = p.OrangeSoft
				}
				row := ui.Row(c.Key(fmt.Sprintf("dbx-opt-%s-%d", runKey, idx))).
					WidthPercent(100).
					Padding(5, 8).
					Gap(6).
					AlignItems(ui.Center).
					Radius(6).
					Background(rowBg).
					Border(1, p.Border).
					Cursor(ui.CursorPointer).
					Label("选择目标 " + t.FormatLabel())
				if row.Hovered() && !isSel {
					row.Background(p.CardHover)
				}
				row.Children(func() {
					if isSel {
						svgIcon(c, "check", 12, p.Orange)
					} else {
						svgIcon(c, "database", 12, p.Muted)
					}
					ui.Text(c, t.FormatLabel()).FontSize(11.5).FontWeight(600).TextColor(p.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
					if t.DBType != "" {
						ui.Box(c).Padding(1, 5).Radius(4).Background(p.WellBg).Shrink(0).Children(func() {
							ui.Text(c, strings.ToUpper(t.DBType)).Font("monospace").FontSize(9.5).TextColor(p.Muted).SingleLine()
						})
					}
					if t.IsProd {
						ui.Box(c).Padding(1, 5).Radius(4).Background(p.Red).Shrink(0).Children(func() {
							ui.Text(c, "PROD").Font("monospace").FontSize(9.5).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
						})
					}
					if !fromBinding && v.client != nil {
						bindBtn := linkageChipBtn(c, fmt.Sprintf("dbx-bind-%s-%d", runKey, idx), p, "", "设为项目默认", "保存为当前项目的默认 DBX 数据库绑定", p.CardBg, p.Border, p.Blue)
						if bindBtn.Clicked() {
							v.bindDBXTargetToProject(rt, snap, t)
						}
					}
				})
				if row.Clicked() {
					rt.mu.Lock()
					rt.dbxTargetOverride[snap.SessionKey] = t.ID
					rt.dbxSelectorOpenKey = ""
					rt.mu.Unlock()
				}
			}
		})
}

func (v *View) renderSQLConfirmBanner(c *ui.Context, p theme.Palette, rt *linkageRuntime, snap viewSnapshot, conf *sqlConfirmState) {
	isHigh := conf.Target.IsProd || conf.Classification.RiskLevel == "destructive"
	bg, border, accent := p.AmberSoft, p.Amber.Alpha(0.55), p.Amber
	if isHigh {
		bg, border, accent = p.RedSoft, p.Red.Alpha(0.55), p.Red
	}
	riskBadge := "WRITE"
	if conf.Classification.RiskLevel == "destructive" {
		riskBadge = "DESTRUCTIVE"
	}

	ui.Column(c.Key("sql-confirm-"+conf.RunKey)).
		WidthPercent(100).
		Padding(9, 12).
		Gap(6).
		Background(bg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(border).
		Children(func() {
			ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
				svgIcon(c, "alert-triangle", 14, accent)
				ui.Text(c, "安全确认：写入 / DDL SQL 执行保护").FontSize(12).FontWeight(700).TextColor(accent).SingleLine()
				ui.Box(c).Padding(1, 6).Radius(4).Background(accent).Shrink(0).Children(func() {
					ui.Text(c, riskBadge).Font("monospace").FontSize(9.5).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
				})
				if conf.Target.IsProd {
					ui.Box(c).Padding(1, 6).Radius(4).Background(p.Red).Shrink(0).Children(func() {
						ui.Text(c, "PROD").Font("monospace").FontSize(9.5).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
					})
				}
				ui.Text(c, "目标："+conf.Target.FormatLabel()).Font("monospace").FontSize(11).TextColor(p.Ink).SingleLine()
			})

			if conf.Detail != "" {
				ui.Text(c, conf.Detail).FontSize(11.5).TextColor(p.Ink).Wrap()
			}
			for _, warn := range conf.Classification.Warnings {
				ui.Text(c, "• "+warn).FontSize(11).TextColor(accent).Wrap()
			}

			ui.Row(c).Gap(8).AlignItems(ui.Center).PaddingTop(2).Children(func() {
				cancelBtn := linkageChipBtn(c, "sql-conf-cancel-"+conf.RunKey, p, "x", "取消", "放弃本次执行", p.CardBg, p.Border, p.Ink)
				if cancelBtn.Clicked() {
					rt.mu.Lock()
					delete(rt.dbxPendingConfirm, conf.RunKey)
					rt.mu.Unlock()
				}
				confirmBtn := linkageChipBtn(c, "sql-conf-go-"+conf.RunKey, p, "play", "确认执行", "已核对 SQL 与目标库，立即执行", accent, accent, ui.Hex("#FFFFFF"))
				if confirmBtn.Clicked() {
					tCopy := conf.Target
					v.triggerDBXSQLRun(rt, snap, conf.RunKey, conf.SQL, conf.SourceKind, conf.SourceLabel, conf.SourcePath, &tCopy, true)
				}
				dbxBtn := linkageChipBtn(c, "sql-conf-dbx-"+conf.RunKey, p, "database", "改在 DBX 检查", "打开右侧 DBX 数据库工作台手动检查", p.CardBg, p.Border, p.Muted)
				if dbxBtn.Clicked() {
					v.openSQLInDBX(c, conf.SourceLabel, conf.SQL)
				}
			})
		})
}

func (v *View) renderInlineSQLResultCard(c *ui.Context, p theme.Palette, rt *linkageRuntime, snap viewSnapshot, run *sqlRunState) {
	res := run.Result
	var stmts []api.DBXStatementResult
	if res != nil {
		stmts = res.Results
	}
	safeIdx := run.ActiveStmt
	if safeIdx < 0 || safeIdx >= len(stmts) {
		safeIdx = 0
	}
	var curStmt *api.DBXStatementResult
	if len(stmts) > 0 {
		curStmt = &stmts[safeIdx]
	}
	isErr := run.Err != "" || (res != nil && (!res.OK || res.Error != "")) || (curStmt != nil && curStmt.Error != "")
	isProd := run.Target.IsProd || (res != nil && res.IsProd)
	totalRows := 0
	for _, s := range stmts {
		totalRows += s.RowCount
	}

	buildResultMarkdown := func() string {
		if res != nil {
			return FormatSQLResultMarkdown(*res, run.SourceLabel, run.SQL)
		}
		return fmt.Sprintf("SQL 执行失败（`%s`）：\n```text\n%s\n```", run.Target.FormatLabel(), run.Err)
	}

	ui.Column(c.Key("sql-res-"+run.ID)).
		WidthPercent(100).
		Background(p.CardBg).
		BorderWidth(1, 0, 0, 0).
		BorderColor(p.Border).
		Children(func() {
			// Result status header
			ui.Row(c).
				WidthPercent(100).
				Padding(6, 10).
				Gap(7).
				AlignItems(ui.Center).
				Wrap().
				Background(p.CardActive).
				BorderWidth(0, 0, 1, 0).
				BorderColor(p.Border).
				Children(func() {
					switch {
					case run.Running:
						ui.Row(c).Padding(1.5, 7).Gap(5).Radius(99).Background(p.BlueSoft).AlignItems(ui.Center).Shrink(0).Children(func() {
							theme.LiveSpinner(c, p, 10.5)
							ui.Text(c, "执行中…").FontSize(10.5).FontWeight(650).TextColor(p.Blue).SingleLine()
						})
					case isErr:
						ui.Row(c).Padding(1.5, 7).Gap(4).Radius(99).Background(p.RedSoft).AlignItems(ui.Center).Shrink(0).Children(func() {
							svgIcon(c, "x-circle", 11, p.Red)
							ui.Text(c, "执行失败").FontSize(10.5).FontWeight(650).TextColor(p.Red).SingleLine()
						})
					default:
						ui.Row(c).Padding(1.5, 7).Gap(4).Radius(99).Background(p.EmeraldSoft).AlignItems(ui.Center).Shrink(0).Children(func() {
							svgIcon(c, "check", 11, p.Emerald)
							ui.Text(c, "执行成功").FontSize(10.5).FontWeight(650).TextColor(p.Emerald).SingleLine()
						})
					}

					ui.Text(c, run.Target.FormatLabel()).Font("monospace").FontSize(11).TextColor(p.Muted).SingleLine()
					if isProd {
						ui.Box(c).Padding(0.5, 4).Radius(4).Background(p.Red).Shrink(0).Children(func() {
							ui.Text(c, "PROD").Font("monospace").FontSize(9).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
						})
					}
					if res != nil && !run.Running {
						ui.Text(c, "·").FontSize(11).TextColor(p.Subtle).SingleLine()
						ui.Text(c, fmt.Sprintf("%d ms", res.TotalElapsedMs)).Font("monospace").FontSize(11).TextColor(p.Subtle).SingleLine()
						if len(stmts) > 0 {
							ui.Text(c, "·").FontSize(11).TextColor(p.Subtle).SingleLine()
							rowText := fmt.Sprintf("%d 行", totalRows)
							if res.Truncated {
								rowText += "（已截断）"
							}
							ui.Text(c, rowText).Font("monospace").FontSize(11).TextColor(p.Subtle).SingleLine()
						}
					}

					ui.Spacer(c)

					if run.Running {
						cBtn := linkageChipBtn(c, "sql-res-cancel-"+run.ID, p, "stop", "取消", "取消执行", p.RedSoft, p.Red, p.Red)
						if cBtn.Clicked() {
							v.cancelDBXSQLRun(rt, run.ID)
						}
					}
					foldLbl := "收起"
					if run.Collapsed {
						foldLbl = "展开"
					}
					fBtn := linkageChipBtn(c, "sql-res-fold-"+run.ID, p, "", foldLbl, "展开或收起执行结果", p.CardBg, p.Border, p.Muted)
					if fBtn.Clicked() {
						rt.mu.Lock()
						if cur := rt.dbxRuns[run.ID]; cur != nil {
							cur.Collapsed = !cur.Collapsed
						}
						rt.mu.Unlock()
					}
					xBtn := linkageChipBtn(c, "sql-res-close-"+run.ID, p, "x", "", "关闭结果卡片", p.CardBg, p.Border, p.Muted)
					if xBtn.Clicked() {
						var cancelFn context.CancelFunc
						rt.mu.Lock()
						if cur := rt.dbxRuns[run.ID]; cur != nil {
							cancelFn = cur.CancelFn
						}
						delete(rt.dbxRuns, run.ID)
						rt.mu.Unlock()
						if cancelFn != nil {
							cancelFn()
						}
					}
				})

			if run.Collapsed {
				return
			}

			if run.Running {
				ui.Box(c).WidthPercent(100).Padding(12, 14).Children(func() {
					ui.Text(c, "正在通过 DBX 执行查询，请稍候…").FontSize(12).TextColor(p.Muted)
				})
				return
			}

			// Multi-statement tab selector
			if len(stmts) > 1 {
				ui.Row(c).WidthPercent(100).Padding(5, 10).Gap(5).Wrap().BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
					for idx, st := range stmts {
						idx := idx
						lbl := fmt.Sprintf("语句 %d", idx+1)
						if st.Error != "" {
							lbl += " · 失败"
						} else if len(st.Columns) > 0 {
							lbl += fmt.Sprintf(" · %d 行", st.RowCount)
						} else if st.AffectedRows != nil {
							lbl += fmt.Sprintf(" · 影响 %d 行", *st.AffectedRows)
						}
						bg, bd, ink := p.CardBg, p.Border, p.Muted
						if idx == safeIdx {
							bg, bd, ink = p.OrangeSoft, p.Orange, p.Orange
						}
						tb := linkageChipBtn(c, fmt.Sprintf("sql-stmt-%s-%d", run.ID, idx), p, "", lbl, "", bg, bd, ink)
						if tb.Clicked() {
							rt.mu.Lock()
							if cur := rt.dbxRuns[run.ID]; cur != nil {
								cur.ActiveStmt = idx
							}
							rt.mu.Unlock()
						}
					}
				})
			}

			// Body: error banner OR tabular grid OR affected rows summary
			switch {
			case run.Err != "":
				ui.Row(c).WidthPercent(100).Padding(10, 12).Gap(8).Background(p.RedSoft).AlignItems(ui.Start).Children(func() {
					svgIcon(c, "alert-triangle", 14, p.Red)
					ui.Text(c, run.Err).Font("monospace").FontSize(11.5).LineHeight(1.45).TextColor(p.Red).Selectable().Wrap().Grow(1)
				})
			case curStmt != nil && curStmt.Error != "":
				ui.Row(c).WidthPercent(100).Padding(10, 12).Gap(8).Background(p.RedSoft).AlignItems(ui.Start).Children(func() {
					svgIcon(c, "alert-triangle", 14, p.Red)
					ui.Text(c, curStmt.Error).Font("monospace").FontSize(11.5).LineHeight(1.45).TextColor(p.Red).Selectable().Wrap().Grow(1)
				})
			case res != nil && !res.OK && res.Error != "":
				ui.Row(c).WidthPercent(100).Padding(10, 12).Gap(8).Background(p.RedSoft).AlignItems(ui.Start).Children(func() {
					svgIcon(c, "alert-triangle", 14, p.Red)
					ui.Text(c, res.Error).Font("monospace").FontSize(11.5).LineHeight(1.45).TextColor(p.Red).Selectable().Wrap().Grow(1)
				})
			case curStmt != nil && len(curStmt.Columns) > 0:
				v.renderSQLTabularGrid(c, p, run.ID, *curStmt)
			default:
				summary := "执行成功，无返回结果集。"
				if curStmt != nil && curStmt.AffectedRows != nil {
					summary = fmt.Sprintf("执行成功，影响 %d 行。", *curStmt.AffectedRows)
				} else if curStmt != nil && curStmt.Message != "" {
					summary = curStmt.Message
				}
				ui.Box(c).WidthPercent(100).Padding(10, 12).Children(func() {
					ui.Text(c, summary).FontSize(12).TextColor(p.Muted)
				})
			}

			// Footer actions: Copy CSV / Copy JSON / Copy Markdown / Quote to Composer / Send to Session / Open in DBX
			ui.Row(c).
				WidthPercent(100).
				Padding(6, 10).
				Gap(6).
				AlignItems(ui.Center).
				Wrap().
				Background(p.CardActive).
				BorderWidth(1, 0, 0, 0).
				BorderColor(p.Border).
				Children(func() {
					if res != nil && curStmt != nil && len(curStmt.Columns) > 0 {
						csvBtn := linkageChipBtn(c, "sql-csv-"+run.ID, p, "copy", "复制 CSV", "复制当前结果集为 CSV", p.CardBg, p.Border, p.Ink)
						if csvBtn.Clicked() {
							writeLinkageClipboard(c, rt, FormatSQLResultCSV(*res, safeIdx))
							v.store.PushToast("已复制 CSV 结果", state.ToastSuccess, 1800*time.Millisecond)
						}
					}
					if res != nil {
						jsonBtn := linkageChipBtn(c, "sql-json-"+run.ID, p, "code", "复制 JSON", "复制结果为 JSON", p.CardBg, p.Border, p.Ink)
						if jsonBtn.Clicked() {
							writeLinkageClipboard(c, rt, FormatSQLResultJSON(*res))
							v.store.PushToast("已复制 JSON 结果", state.ToastSuccess, 1800*time.Millisecond)
						}
					}
					mdBtn := linkageChipBtn(c, "sql-md-"+run.ID, p, "copy", "复制 Markdown", "复制结果为 Markdown 表格", p.CardBg, p.Border, p.Muted)
					if mdBtn.Clicked() {
						writeLinkageClipboard(c, rt, buildResultMarkdown())
						v.store.PushToast("已复制 Markdown 结果", state.ToastSuccess, 1800*time.Millisecond)
					}

					ui.Spacer(c)

					quoteBtn := linkageChipBtn(c, "sql-quote-"+run.ID, p, "chat", "引用结果到输入框", "将 SQL 执行结果填入输入框以便继续对话", p.CardBg, p.Border, p.Ink)
					if quoteBtn.Clicked() {
						v.appendQuoteToComposer(c, buildResultMarkdown())
					}
					if snap.HasSession {
						sendBtn := linkageChipBtn(c, "sql-send-"+run.ID, p, "send", "发给当前会话", "直接将执行结果发送给当前会话 Agent", p.Blue, p.Blue, ui.Hex("#FFFFFF"))
						if sendBtn.Clicked() {
							v.sendTextDirectlyToSession(buildResultMarkdown())
						}
					}
					dbxBtn := linkageChipBtn(c, "sql-res-dbx-"+run.ID, p, "database", "在 DBX 打开", "在右侧 DBX 工作台查看完整结果与表结构", p.CardBg, p.Border, p.Muted)
					if dbxBtn.Clicked() {
						v.openSQLInDBX(c, run.SourceLabel, run.SQL)
					}
				})
		})
}

func (v *View) renderSQLTabularGrid(c *ui.Context, p theme.Palette, runID string, stmt api.DBXStatementResult) {
	cols := stmt.Columns
	truncatedCols := false
	if len(cols) > maxInlineTableCols {
		cols = cols[:maxInlineTableCols]
		truncatedCols = true
	}
	rows := stmt.Rows
	truncatedRows := false
	if len(rows) > maxInlineTableRows {
		rows = rows[:maxInlineTableRows]
		truncatedRows = true
	}

	// Estimate balanced column widths (in DIPs) so cells align cleanly across header and rows,
	// accounting for CJK full-width characters.
	colWidths := make([]float32, len(cols))
	for ci, col := range cols {
		maxUnits := visualRuneWidth(col.Name)
		for _, row := range rows {
			if ci < len(row) {
				n := visualRuneWidth(FormatCellDisplay(row[ci], 36))
				if n > maxUnits {
					maxUnits = n
				}
			}
		}
		w := float32(maxUnits)*7.2 + 24
		if w < 82 {
			w = 82
		}
		if w > 260 {
			w = 260
		}
		colWidths[ci] = w
	}

	ui.ScrollHorizontal(c.Key("sql-tbl-scroll-"+runID)).
		WidthPercent(100).
		Children(func() {
			ui.Column(c).Children(func() {
				// Header row
				ui.Row(c).
					Background(p.WellBg).
					BorderWidth(0, 0, 1, 0).
					BorderColor(p.Border).
					Children(func() {
						for ci, col := range cols {
							tip := col.Name
							if col.DataType != "" {
								tip += " (" + col.DataType + ")"
							}
							ui.Box(c.Key(fmt.Sprintf("sql-th-%s-%d", runID, ci))).
								Width(colWidths[ci]).
								Padding(5, 8).
								BorderWidth(0, 1, 0, 0).
								BorderColor(p.Border).
								Tooltip(tip).
								Shrink(0).
								Children(func() {
									ui.Text(c, col.Name).
										Font("monospace").
										FontSize(11).
										FontWeight(700).
										TextColor(p.Ink).
										SingleLine().
										Ellipsis("…")
								})
						}
					})

				if len(rows) == 0 {
					ui.Box(c).Padding(10, 12).Children(func() {
						ui.Text(c, "（0 行结果）").Font("monospace").FontSize(11.5).TextColor(p.Subtle)
					})
					return
				}

				// Data rows
				for ri, row := range rows {
					rowBg := p.CardBg
					if ri%2 == 1 {
						rowBg = p.CardActive
					}
					ui.Row(c.Key(fmt.Sprintf("sql-tr-%s-%d", runID, ri))).
						Background(rowBg).
						BorderWidth(0, 0, 1, 0).
						BorderColor(p.Border.Alpha(0.55)).
						Children(func() {
							for ci := range cols {
								var cellVal any
								if ci < len(row) {
									cellVal = row[ci]
								}
								isNull := cellVal == nil
								disp := FormatCellDisplay(cellVal, 64)
								txtCol := p.Ink
								if isNull {
									txtCol = p.Subtle
								}
								cell := ui.Box(c.Key(fmt.Sprintf("sql-td-%s-%d-%d", runID, ri, ci))).
									Width(colWidths[ci]).
									Padding(4.5, 8).
									BorderWidth(0, 1, 0, 0).
									BorderColor(p.Border.Alpha(0.4)).
									Cursor(ui.CursorPointer).
									Tooltip(disp + "\n（点击复制单元格）").
									Shrink(0)
								if cell.Hovered() {
									cell.Background(p.BlueSoft)
								}
								cell.Children(func() {
									ui.Text(c, disp).
										Font("monospace").
										FontSize(11).
										TextColor(txtCol).
										SingleLine().
										Ellipsis("…")
								})
								if cell.Clicked() {
									rawVal := formatCellRaw(cellVal)
									if isNull {
										rawVal = "NULL"
									}
									writeLinkageClipboard(c, linkagesFor(v), rawVal)
									v.store.PushToast("已复制单元格内容", state.ToastSuccess, 1600*time.Millisecond)
								}
							}
						})
				}

				if truncatedRows || truncatedCols {
					note := fmt.Sprintf("仅预览前 %d / %d 行", len(rows), len(stmt.Rows))
					if truncatedCols {
						note += fmt.Sprintf(" · %d / %d 列", len(cols), len(stmt.Columns))
					}
					note += "（复制 CSV/JSON 或在 DBX 打开查看完整结果）"
					ui.Box(c).Padding(5, 10).Children(func() {
						ui.Text(c, note).FontSize(10.5).TextColor(p.Subtle).SingleLine()
					})
				}
			})
		})
}

func (v *View) renderBastionConfirmBanner(c *ui.Context, p theme.Palette, rt *linkageRuntime, conf *bastionConfirmState) {
	ui.Column(c.Key("bastion-conf-"+conf.BlockKey)).
		WidthPercent(100).
		Padding(9, 12).
		Gap(6).
		Background(p.RedSoft).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Red.Alpha(0.55)).
		Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
				svgIcon(c, "alert-triangle", 14, p.Red)
				ui.Text(c, "高危 Shell 命令确认").FontSize(12).FontWeight(700).TextColor(p.Red).SingleLine()
				hostDesc := conf.SessionTitle
				if conf.Host != "" {
					hostDesc = fmt.Sprintf("%s (%s@%s:%d)", conf.SessionTitle, conf.Username, conf.Host, conf.Port)
				}
				ui.Text(c, hostDesc).Font("monospace").FontSize(11).TextColor(p.Ink).SingleLine()
			})
			ui.Text(c, "该命令包含删除、权限或服务变更操作，请确认无误后继续执行。").FontSize(11.5).TextColor(p.Ink).Wrap()
			ui.Row(c).Gap(8).Children(func() {
				cancelBtn := linkageChipBtn(c, "bsh-conf-cancel-"+conf.BlockKey, p, "x", "取消", "取消执行", p.CardBg, p.Border, p.Ink)
				if cancelBtn.Clicked() {
					rt.mu.Lock()
					delete(rt.bastionPendingConfirm, conf.BlockKey)
					rt.mu.Unlock()
				}
				okBtn := linkageChipBtn(c, "bsh-conf-go-"+conf.BlockKey, p, "play", "确认执行", "在远程 SSH 终端执行命令", p.Red, p.Red, ui.Hex("#FFFFFF"))
				if okBtn.Clicked() {
					v.triggerBastionShellRun(rt, conf.BlockKey, api.BastionSessionSummary{
						ID:       conf.SessionID,
						Title:    conf.SessionTitle,
						Host:     conf.Host,
						Port:     conf.Port,
						Username: conf.Username,
					}, conf.Command, true)
				}
			})
		})
}

func (v *View) renderBastionResultCard(c *ui.Context, p theme.Palette, rt *linkageRuntime, run *bastionRunState) {
	ui.Column(c.Key("bastion-res-"+run.BlockKey)).
		WidthPercent(100).
		Background(p.CardBg).
		BorderWidth(1, 0, 0, 0).
		BorderColor(p.Border).
		Children(func() {
			ui.Row(c).WidthPercent(100).Padding(6, 10).Gap(6).AlignItems(ui.Center).Background(p.CardActive).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				switch {
				case run.Running:
					theme.LiveSpinner(c, p, 11)
					ui.Text(c, "正在远程终端执行…").FontSize(11).FontWeight(650).TextColor(p.Blue).SingleLine()
				case run.Err != "":
					svgIcon(c, "x-circle", 12, p.Red)
					ui.Text(c, "执行失败").FontSize(11).FontWeight(650).TextColor(p.Red).SingleLine()
				case run.Result != nil && run.Result.TimedOut:
					svgIcon(c, "alert-triangle", 12, p.Amber)
					ui.Text(c, "已超时（部分输出）").FontSize(11).FontWeight(650).TextColor(p.Amber).SingleLine()
				case run.Result != nil && run.Result.OK:
					svgIcon(c, "check", 12, p.Emerald)
					ui.Text(c, fmt.Sprintf("exit %d", run.Result.ExitCode)).Font("monospace").FontSize(11).FontWeight(650).TextColor(p.Emerald).SingleLine()
				default:
					svgIcon(c, "x-circle", 12, p.Red)
					code := -1
					if run.Result != nil {
						code = run.Result.ExitCode
					}
					ui.Text(c, fmt.Sprintf("exit %d", code)).Font("monospace").FontSize(11).FontWeight(650).TextColor(p.Red).SingleLine()
				}
				meta := run.SessionTitle
				if run.Result != nil && run.Result.DurationMS > 0 {
					meta += fmt.Sprintf(" · %d ms", run.Result.DurationMS)
				}
				ui.Text(c, meta).Font("monospace").FontSize(11).TextColor(p.Subtle).SingleLine()
				ui.Spacer(c)
				if !run.Running {
					sendBtn := linkageChipBtn(c, "bsh-quote-"+run.BlockKey, p, "chat", "发给 Agent 继续排查", "将远程命令输出填入输入框", p.EmeraldSoft, p.Emerald.Alpha(0.45), p.Emerald)
					if sendBtn.Clicked() {
						body := ""
						if run.Result != nil {
							body = fmt.Sprintf("我已在「%s」执行命令（exit=%d）：\n```bash\n%s\n```\n输出如下，请继续协助排查：\n```text\n%s\n```",
								run.SessionTitle, run.Result.ExitCode, run.Command, strings.TrimSpace(run.Result.Output))
						} else {
							body = fmt.Sprintf("在「%s」执行命令失败：%s", run.SessionTitle, run.Err)
						}
						v.appendQuoteToComposer(c, body)
					}
				}
				termBtn := linkageChipBtn(c, "bsh-term-"+run.BlockKey, p, "terminal", "查看终端", "打开右侧 SSH 桥接面板", p.CardBg, p.Border, p.Muted)
				if termBtn.Clicked() {
					v.openSidecar(sidecarTabBastion)
				}
				closeBtn := linkageChipBtn(c, "bsh-close-"+run.BlockKey, p, "x", "", "关闭输出", p.CardBg, p.Border, p.Muted)
				if closeBtn.Clicked() {
					rt.mu.Lock()
					delete(rt.bastionRuns, run.BlockKey)
					rt.mu.Unlock()
				}
			})

			outText := run.Err
			if outText == "" && run.Result != nil {
				outText = run.Result.Output
			}
			if !run.Running && strings.TrimSpace(outText) != "" {
				ui.Box(c).WidthPercent(100).Padding(8, 12).Background(p.CodeBg).Children(func() {
					ui.Text(c, truncateRunesEllipsis(strings.TrimSpace(outText), 1600)).
						Font("monospace").
						FontSize(11.5).
						LineHeight(1.45).
						TextColor(p.Ink).
						Selectable().
						Wrap()
				})
			}
		})
}

// --- Mermaid Diagram Braun Card ---

type mermaidSummary struct {
	DiagramKind string
	LineCount   int
	EdgeCount   int
	Preview     []string
}

func ParseMermaidSummary(code string) mermaidSummary {
	lines := strings.Split(strings.TrimSpace(code), "\n")
	sum := mermaidSummary{DiagramKind: "MERMAID"}
	for _, raw := range lines {
		ln := strings.TrimSpace(raw)
		if ln == "" || strings.HasPrefix(ln, "%%") {
			continue
		}
		sum.LineCount++
		if sum.LineCount == 1 {
			fields := strings.Fields(ln)
			if len(fields) > 0 {
				sum.DiagramKind = strings.ToUpper(fields[0])
			}
			continue
		}
		if strings.Contains(ln, "-->") || strings.Contains(ln, "->>") || strings.Contains(ln, "---") || strings.Contains(ln, "==>") || strings.Contains(ln, "->") {
			sum.EdgeCount++
		}
		if len(sum.Preview) < 6 {
			sum.Preview = append(sum.Preview, ln)
		}
	}
	return sum
}

func (v *View) renderMermaidCodeCard(c *ui.Context, p theme.Palette, rt *linkageRuntime, blockKey, code string, b *markdown.CodeBlockView) {
	rt.mu.RLock()
	showSource := rt.mermaidShowSource[blockKey]
	rt.mu.RUnlock()
	sum := ParseMermaidSummary(code)

	ui.Column(c.Key("mermaid-card-"+blockKey)).
		WidthPercent(100).
		Radius(10).
		Background(p.CardBg).
		Border(1, p.Border).
		Clip().
		Children(func() {
			ui.Row(c).
				WidthPercent(100).
				Padding(6, 10).
				Gap(6).
				AlignItems(ui.Center).
				Background(p.CardActive).
				BorderWidth(0, 0, 1, 0).
				BorderColor(p.Border).
				Children(func() {
					svgIcon(c, "prism", 13, p.Violet)
					ui.Text(c, "Mermaid 图表").FontSize(11.5).FontWeight(650).TextColor(p.Ink).SingleLine()
					ui.Box(c).Padding(1, 6).Radius(4).Background(p.VioletSoft).Shrink(0).Children(func() {
						ui.Text(c, sum.DiagramKind).Font("monospace").FontSize(9.5).FontWeight(700).TextColor(p.Violet).SingleLine()
					})
					if sum.EdgeCount > 0 {
						ui.Text(c, fmt.Sprintf("%d 条关系 · %d 行", sum.EdgeCount, sum.LineCount)).Font("monospace").FontSize(10.5).TextColor(p.Subtle).SingleLine()
					}
					ui.Spacer(c)
					srcLbl := "查看源码"
					if showSource {
						srcLbl = "结构概览"
					}
					srcBtn := linkageChipBtn(c, "mmd-src-"+blockKey, p, "code", srcLbl, "切换 Mermaid 结构概览与源码", p.CardBg, p.Border, p.Muted)
					if srcBtn.Clicked() {
						rt.mu.Lock()
						rt.mermaidShowSource[blockKey] = !showSource
						rt.mu.Unlock()
					}
					prevBtn := linkageChipBtn(c, "mmd-sidecar-"+blockKey, p, "eye", "侧栏预览", "在右侧工作台展开预览 Mermaid 图表", p.VioletSoft, p.Violet.Alpha(0.4), p.Violet)
					if prevBtn.Clicked() {
						v.openInlineArtifactInSidecar("mermaid", "Mermaid 架构图.mmd", code)
					}
					cpBtn := linkageChipBtn(c, "mmd-copy-"+blockKey, p, "copy", "复制", "复制 Mermaid 源码", p.CardBg, p.Border, p.Muted)
					if cpBtn.Clicked() {
						writeLinkageClipboard(c, rt, code)
						v.store.PushToast("已复制 Mermaid 图表源码", state.ToastSuccess, 1800*time.Millisecond)
					}
				})

			if showSource {
				ui.Box(c).WidthPercent(100).Padding(8, 12).Background(p.CodeBg).Children(func() {
					b.Body(c)
				})
				return
			}

			ui.Column(c).WidthPercent(100).Padding(10, 14).Gap(4).Background(p.CodeBg).Children(func() {
				for idx, line := range sum.Preview {
					ui.Text(c.Key(fmt.Sprintf("mmd-ln-%s-%d", blockKey, idx)), line).
						Font("monospace").
						FontSize(11.5).
						LineHeight(1.45).
						TextColor(p.Ink).
						SingleLine().
						Ellipsis("…")
				}
				if sum.LineCount > len(sum.Preview)+1 {
					ui.Text(c, fmt.Sprintf("… 其余 %d 行，点击「侧栏预览」或「查看源码」展开", sum.LineCount-len(sum.Preview)-1)).
						FontSize(11).
						TextColor(p.Subtle)
				}
			})
		})
}

// --- Message-Level Linkage Extraction & Rendering (1-line hook in chat/stream.go) ---

// ExtractMessageLinkages scans assistant markdown (skipping fenced code blocks) for
// linked .sql workspace files and GitLab CI / Noosphere / Meeting / Todo entity references.
func ExtractMessageLinkages(text, workspace string) extractedMessageLinkages {
	var out extractedMessageLinkages
	if strings.TrimSpace(text) == "" {
		return out
	}
	seenSQL := make(map[string]bool)
	seenChips := make(map[string]bool)

	addSQLFile := func(rawTarget string) {
		clean, line, _ := parseLocalFileHrefWithLine(rawTarget)
		if clean == "" || !IsSQLFilePath(clean) {
			return
		}
		lower := strings.ToLower(clean)
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
			return
		}
		full := resolveInlinePathWithWorkspace(clean, workspace)
		norm := normalizePathKey(full)
		if seenSQL[norm] {
			return
		}
		seenSQL[norm] = true
		out.SQLFiles = append(out.SQLFiles, messageSQLFileRef{
			Path:        full,
			DisplayPath: clean,
			FileName:    baseNameOfPath(full),
			Line:        line,
		})
	}

	addChip := func(chip messageEntityChip) {
		key := chip.Kind + "::" + chip.Label + "::" + chip.Target
		if seenChips[key] || len(out.EntityChips) >= 10 {
			return
		}
		seenChips[key] = true
		out.EntityChips = append(out.EntityChips, chip)
	}

	lines := strings.Split(text, "\n")
	var fenceChar byte
	fenceLen := 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if fenceChar == 0 {
			if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
				ch := trimmed[0]
				n := 0
				for n < len(trimmed) && trimmed[n] == ch {
					n++
				}
				if n >= 3 {
					fenceChar = ch
					fenceLen = n
					continue
				}
			}
		} else {
			n := 0
			for n < len(trimmed) && trimmed[n] == fenceChar {
				n++
			}
			if n >= fenceLen && strings.TrimSpace(trimmed[n:]) == "" {
				fenceChar = 0
				fenceLen = 0
			}
			continue
		}

		// 1. Markdown links -> SQL files
		for _, m := range mdLinkInlineRe.FindAllStringSubmatch(line, -1) {
			if len(m) >= 4 && m[1] != "!" {
				addSQLFile(m[3])
			}
		}
		// 2. Backticked SQL file paths (e.g. `migrations/001_init.sql`)
		for _, span := range inlineCodeTickRe.FindAllString(line, -1) {
			inner := strings.Trim(span, "`")
			if looksLikeInlineCodeFileRef(inner) && IsSQLFilePath(inner) {
				addSQLFile(inner)
			}
		}

		// 3. GitLab CI Pipelines / Jobs / MRs
		for _, m := range reGitLabPipeline.FindAllStringSubmatch(line, -1) {
			pid, _ := strconv.ParseInt(m[1], 10, 64)
			addChip(messageEntityChip{
				Kind:      "gitlab",
				Label:     fmt.Sprintf("GitLab Pipeline #%s", m[1]),
				Subtitle:  m[0],
				Target:    m[0],
				Pipeline:  pid,
				SidecarTo: sidecarTabGitLab,
			})
		}
		for _, m := range reGitLabJob.FindAllStringSubmatch(line, -1) {
			addChip(messageEntityChip{
				Kind:      "gitlab",
				Label:     fmt.Sprintf("GitLab Job #%s", m[1]),
				Subtitle:  m[0],
				Target:    m[0],
				SidecarTo: sidecarTabGitLab,
			})
		}
		for _, m := range reGitLabMR.FindAllStringSubmatch(line, -1) {
			addChip(messageEntityChip{
				Kind:      "gitlab",
				Label:     fmt.Sprintf("GitLab MR !%s", m[1]),
				Subtitle:  m[0],
				Target:    m[0],
				SidecarTo: sidecarTabGitLab,
			})
		}
		for _, m := range rePipelineHash.FindAllStringSubmatch(line, -1) {
			pid, _ := strconv.ParseInt(m[1], 10, 64)
			addChip(messageEntityChip{
				Kind:      "gitlab",
				Label:     fmt.Sprintf("GitLab Pipeline #%s", m[1]),
				Target:    "pipeline:" + m[1],
				Pipeline:  pid,
				SidecarTo: sidecarTabGitLab,
			})
		}

		// 4. In-app routes: Noosphere / Meetings / Inbox-Todos
		for _, m := range reInAppNoosphere.FindAllStringSubmatch(line, -1) {
			dest := m[1]
			realm, tab := "", state.NoosphereTabPulse
			if u, err := url.Parse(dest); err == nil {
				realm = u.Query().Get("realm")
				if tb := u.Query().Get("tab"); tb != "" {
					tab = tb
				}
			}
			addChip(messageEntityChip{
				Kind:    "noosphere",
				Label:   "打开识海",
				Target:  dest,
				RealmID: realm,
				Route:   state.RouteNoosphere,
				SubTab:  tab,
			})
		}
		for _, m := range reInAppMeetings.FindAllStringSubmatch(line, -1) {
			addChip(messageEntityChip{
				Kind:   "meeting",
				Label:  "查看会议纪要",
				Target: m[1],
				Route:  state.RouteMeetings,
			})
		}
		for _, m := range reInAppInbox.FindAllStringSubmatch(line, -1) {
			addChip(messageEntityChip{
				Kind:   "todo",
				Label:  "打开待办收件箱",
				Target: m[1],
				Route:  state.RouteInbox,
			})
		}

		// 5. Structured entity ID tokens (ent_*, mem_*, pri_*, meeting_*, todo_*, preflight_*)
		for _, m := range reEntityIDToken.FindAllStringSubmatch(line, -1) {
			tok := m[1]
			switch {
			case strings.HasPrefix(tok, "ent_"):
				addChip(messageEntityChip{
					Kind:   "noosphere",
					Label:  "识海实体 · " + tok,
					Target: tok,
					Route:  state.RouteNoosphere,
					SubTab: state.NoosphereTabConstellation,
				})
			case strings.HasPrefix(tok, "mem_"), strings.HasPrefix(tok, "pri_"):
				addChip(messageEntityChip{
					Kind:   "noosphere",
					Label:  "识海记忆 · " + tok,
					Target: tok,
					Route:  state.RouteNoosphere,
					SubTab: state.NoosphereTabCodex,
				})
			case strings.HasPrefix(tok, "meeting_"):
				addChip(messageEntityChip{
					Kind:   "meeting",
					Label:  "会议 · " + tok,
					Target: tok,
					Route:  state.RouteMeetings,
				})
			case strings.HasPrefix(tok, "todo_"), strings.HasPrefix(tok, "preflight_"):
				addChip(messageEntityChip{
					Kind:   "todo",
					Label:  "待办 · " + tok,
					Target: tok,
					Route:  state.RouteInbox,
				})
			}
		}
	}

	sort.SliceStable(out.EntityChips, func(i, j int) bool {
		return out.EntityChips[i].Kind < out.EntityChips[j].Kind
	})
	return out
}

func (v *View) cachedMessageLinkages(rt *linkageRuntime, msgID, text, workspace string) extractedMessageLinkages {
	cacheKey := msgID + ":" + strconv.Itoa(len(text)) + ":" + workspace
	rt.mu.RLock()
	if cached, ok := rt.msgCache[cacheKey]; ok {
		rt.mu.RUnlock()
		return cached
	}
	rt.mu.RUnlock()

	computed := ExtractMessageLinkages(text, workspace)
	rt.mu.Lock()
	if len(rt.msgCache) > 256 {
		rt.msgCache = make(map[string]extractedMessageLinkages, 64)
	}
	rt.msgCache[cacheKey] = computed
	rt.mu.Unlock()
	return computed
}

// renderMessageLinkages renders message-level plugin/tool linkages beneath an assistant reply:
//   - Codex interactive HTML visualizations (\uE200visualize\uE202)
//   - Linked .sql workspace file execution / multi-step SQL Runbook card
//   - GitLab CI / Noosphere / Meetings / Todo entity chips
//   - Inline Quick Capture to Noosphere form when toggled open
func (v *View) renderMessageLinkages(c *ui.Context, p theme.Palette, snapPtr *viewSnapshot, msg api.Message, parsed parsedMessageBody) {
	if snapPtr == nil {
		return
	}
	snap := *snapPtr
	rt := linkagesFor(v)
	rt.rememberServices(c)
	ext := v.cachedMessageLinkages(rt, msg.ID, parsed.CleanText, snap.Session.Workspace)

	// 1. Codex HTML Visualization cards
	if len(parsed.Visualizations) > 0 {
		ui.Column(c.Key("vis-list-"+msg.ID)).WidthPercent(100).Gap(6).Children(func() {
			for idx, visPath := range parsed.Visualizations {
				visPath := visPath
				name := baseNameOfPath(visPath)
				card := ui.Row(c.Key(fmt.Sprintf("vis-%s-%d", msg.ID, idx))).
					WidthPercent(100).
					Padding(8, 12).
					Gap(8).
					AlignItems(ui.Center).
					Radius(9).
					Background(p.CardBg).
					Border(1, p.Border)
				card.Children(func() {
					svgIcon(c, "globe", 15, p.Blue)
					ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
						ui.Text(c, "交互可视化预览 · "+name).FontSize(12).FontWeight(650).TextColor(p.Ink).SingleLine().Ellipsis("…")
						ui.Text(c, visPath).Font("monospace").FontSize(10.5).TextColor(p.Subtle).SingleLine().Ellipsis("…")
					})
					openBtn := linkageChipBtn(c, fmt.Sprintf("vis-open-%s-%d", msg.ID, idx), p, "eye", "侧栏预览", "在右侧预览交互 HTML 页面", p.BlueSoft, p.Blue.Alpha(0.45), p.Blue)
					if openBtn.Clicked() {
						v.openSidecarForPath(visPath)
					}
				})
			}
		})
	}

	// 2. Linked .sql workspace file(s) execution bar / multi-step SQL Runbook card
	if len(ext.SQLFiles) > 0 && v.store.IsPluginEnabled("dbx-viewer") {
		v.ensureDBXHydrated(rt, false)
		v.renderLinkedSQLFilesCard(c, p, rt, snap, msg.ID, ext.SQLFiles)
	}

	// 3. Entity & Plugin Linkage Chips (GitLab CI / Noosphere / Meetings / Todo)
	if len(ext.EntityChips) > 0 {
		ui.Row(c.Key("entity-chips-"+msg.ID)).WidthPercent(100).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
			for idx, ch := range ext.EntityChips {
				ch := ch
				if ch.SidecarTo == sidecarTabGitLab && !v.store.IsPluginEnabled("gitlab-ci-viewer") {
					continue
				}
				icon, bg, bd, ink := "link", p.CardBg, p.Border, p.Ink
				switch ch.Kind {
				case "gitlab":
					icon, bg, bd, ink = "git-branch", p.OrangeSoft, p.Orange.Alpha(0.4), p.Orange
				case "noosphere":
					icon, bg, bd, ink = "noosphere", p.VioletSoft, p.Violet.Alpha(0.4), p.Violet
				case "meeting":
					icon, bg, bd, ink = "calendar", p.BlueSoft, p.Blue.Alpha(0.4), p.Blue
				case "todo":
					icon, bg, bd, ink = "check", p.EmeraldSoft, p.Emerald.Alpha(0.4), p.Emerald
				}
				tip := ch.Subtitle
				if tip == "" {
					tip = ch.Label
				}
				chip := linkageChipBtn(c, fmt.Sprintf("ent-chip-%s-%d", msg.ID, idx), p, icon, ch.Label, tip, bg, bd, ink)
				if chip.Clicked() {
					if ch.SidecarTo != "" {
						v.openSidecar(ch.SidecarTo)
					} else if ch.Route == state.RouteNoosphere {
						v.navigateToNoosphere(ch.RealmID, ch.SubTab)
					} else if ch.Route != "" {
						v.store.Navigate(ch.Route, ch.SubTab)
						v.invalidate()
					}
				}
			}
		})
	}

	// 4. Optional Quick Capture to Noosphere inline bar (when toggled open for this message)
	rt.mu.RLock()
	captureOpen := rt.captureMsgID == msg.ID
	rt.mu.RUnlock()
	if captureOpen {
		v.renderQuickNoosphereCaptureBar(c, p, rt, msg.ID, parsed.CleanText)
	}
}

func (v *View) renderLinkedSQLFilesCard(c *ui.Context, p theme.Palette, rt *linkageRuntime, snap viewSnapshot, msgID string, files []messageSQLFileRef) {
	dbxTargets, activeDBX, dbxBound := resolveDBXTargets(rt, snap)
	cardKey := "sql-runbook-" + msgID
	rt.mu.RLock()
	pickerOpen := rt.dbxSelectorOpenKey == cardKey
	rt.mu.RUnlock()

	title := "关联 SQL 脚本"
	if len(files) >= 2 {
		title = fmt.Sprintf("SQL 执行清单（%d 步）", len(files))
	}

	ui.Column(c.Key(cardKey)).
		WidthPercent(100).
		Radius(10).
		Background(p.CardBg).
		Border(1, p.Border).
		Clip().
		Children(func() {
			// Header
			ui.Row(c).WidthPercent(100).Padding(6, 10).Gap(6).AlignItems(ui.Center).Wrap().Background(p.CardActive).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				svgIcon(c, "database", 13, p.Emerald)
				ui.Text(c, title).FontSize(11.5).FontWeight(650).TextColor(p.Ink).SingleLine()
				ui.Spacer(c)
				tLabel := "选择数据库"
				if activeDBX != nil {
					tLabel = activeDBX.FormatLabel()
				}
				tBtn := linkageChipBtn(c, "rb-target-"+msgID, p, "database", tLabel, "切换目标 DBX 数据库", p.CardBg, p.Border, p.Ink)
				if tBtn.Clicked() {
					v.ensureDBXHydrated(rt, len(dbxTargets) == 0)
					rt.mu.Lock()
					if rt.dbxSelectorOpenKey == cardKey {
						rt.dbxSelectorOpenKey = ""
					} else {
						rt.dbxSelectorOpenKey = cardKey
					}
					rt.mu.Unlock()
				}
			})

			if pickerOpen {
				v.renderDBXTargetSelectorPanel(c, p, rt, snap, cardKey, dbxTargets, activeDBX, dbxBound)
			}

			// File rows
			for idx, f := range files {
				f := f
				runKey := "file:" + normalizePathKey(f.Path)
				var run *sqlRunState
				var conf *sqlConfirmState
				rt.mu.RLock()
				if r := rt.dbxRuns[runKey]; r != nil {
					cp := *r
					run = &cp
				}
				if cf := rt.dbxPendingConfirm[runKey]; cf != nil {
					cp := *cf
					conf = &cp
				}
				status := rt.dbxFileStatus[runKey]
				rt.mu.RUnlock()

				ui.Column(c.Key(fmt.Sprintf("rb-step-%s-%d", msgID, idx))).WidthPercent(100).Children(func() {
					ui.Row(c).WidthPercent(100).Padding(6, 10).Gap(6).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.5)).Children(func() {
						if len(files) >= 2 {
							ui.Box(c).Padding(1, 5).Radius(4).Background(p.WellBg).Shrink(0).Children(func() {
								ui.Text(c, fmt.Sprintf("%d", idx+1)).Font("monospace").FontSize(10).FontWeight(700).TextColor(p.Muted).SingleLine()
							})
						}
						ui.Text(c, f.FileName).Font("monospace").FontSize(11.5).FontWeight(600).TextColor(p.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
						if status == "ok" {
							ui.Text(c, "已执行").FontSize(10.5).FontWeight(600).TextColor(p.Emerald).SingleLine()
						} else if status == "err" {
							ui.Text(c, "失败").FontSize(10.5).FontWeight(600).TextColor(p.Red).SingleLine()
						}
						runLbl := "执行 SQL"
						if status == "err" {
							runLbl = "重跑"
						}
						runBtn := linkageChipBtn(c, fmt.Sprintf("rb-run-%s-%d", msgID, idx), p, "play", runLbl, "读取文件并通过 DBX 原地执行", p.OrangeSoft, p.Orange.Alpha(0.5), p.Orange)
						if runBtn.Clicked() {
							v.triggerDBXSQLFileRun(rt, snap, f.Path, f.DisplayPath)
						}
						dbxBtn := linkageChipBtn(c, fmt.Sprintf("rb-dbx-%s-%d", msgID, idx), p, "database", "DBX", "在右侧 DBX 打开", p.CardBg, p.Border, p.Muted)
						if dbxBtn.Clicked() {
							v.openSQLInDBX(c, f.FileName, "-- SQL 文件："+f.Path)
						}
						editBtn := linkageChipBtn(c, fmt.Sprintf("rb-edit-%s-%d", msgID, idx), p, "code", "源码", "在右侧代码编辑器打开", p.CardBg, p.Border, p.Muted)
						if editBtn.Clicked() {
							v.openSidecarForPathAtLine(f.Path, f.Line, f.Line)
						}
					})
					if conf != nil {
						v.renderSQLConfirmBanner(c, p, rt, snap, conf)
					}
					if run != nil {
						v.renderInlineSQLResultCard(c, p, rt, snap, run)
					}
				})
			}
		})
}

// renderFooterLinkageActions renders optional linkage icons in the assistant footer toolbar
// (e.g., Quick Capture to Noosphere). Safe to call as a 1-line hook in chat/stream.go.
func (v *View) renderFooterLinkageActions(c *ui.Context, p theme.Palette, msgID, body string) {
	if strings.TrimSpace(body) == "" {
		return
	}
	rt := linkagesFor(v)
	rt.mu.RLock()
	active := rt.captureMsgID == msgID
	rt.mu.RUnlock()

	btn := ui.Box(c.Key("noo-cap-btn-"+msgID)).
		Size(24, 24).
		Center().
		Radius(6).
		Cursor(ui.CursorPointer).
		Tooltip("记入识海记忆").
		Label("记入识海").
		Shrink(0)
	icCol := p.Subtle
	if active {
		btn.Background(p.VioletSoft)
		icCol = p.Violet
	} else if btn.Hovered() {
		btn.Background(p.CardHover)
		icCol = p.Violet
	}
	btn.Children(func() {
		svgIcon(c, "noosphere", 13, icCol)
	})
	if btn.Clicked() {
		v.toggleNoosphereCapture(msgID, body)
	}
}

func visualRuneWidth(s string) int {
	n := 0
	for _, r := range s {
		if r > 0x7F {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// toggleNoosphereCapture opens or closes the inline Quick Capture to Noosphere form for msgID.
func (v *View) toggleNoosphereCapture(msgID, text string) {
	rt := linkagesFor(v)
	rt.mu.Lock()
	if rt.captureMsgID == msgID {
		rt.captureMsgID = ""
	} else {
		rt.captureMsgID = msgID
		rt.captureKind = "insight"
		rt.captureRealmID = "realm_work"
		first := strings.TrimSpace(text)
		if idx := strings.IndexByte(first, '\n'); idx > 0 {
			first = first[:idx]
		}
		first = strings.TrimLeft(first, "#>-*• ")
		if first == "" {
			first = "对话摘录"
		}
		rt.captureTitle = truncateRunesEllipsis(first, 48)
	}
	rt.mu.Unlock()
	v.invalidate()
}

func (v *View) renderQuickNoosphereCaptureBar(c *ui.Context, p theme.Palette, rt *linkageRuntime, msgID, body string) {
	rt.mu.Lock()
	title := rt.captureTitle
	kind := rt.captureKind
	realmID := rt.captureRealmID
	saving := rt.captureSaving
	rt.mu.Unlock()

	ui.Row(c.Key("noo-cap-"+msgID)).
		WidthPercent(100).
		Padding(7, 10).
		Gap(6).
		AlignItems(ui.Center).
		Radius(9).
		Background(p.CardActive).
		Border(1, p.Violet.Alpha(0.45)).
		Children(func() {
			svgIcon(c, "noosphere", 13.5, p.Violet)
			ui.Text(c, "记入识海").FontSize(11.5).FontWeight(650).TextColor(p.Violet).SingleLine().Shrink(0)
			ui.TextInputBase(c.Key("noo-cap-title-"+msgID), &title).
				Grow(1).
				MinWidth(120).
				FontSize(12).
				TextColor(p.Ink).
				Placeholder("输入简短标题…").
				PlaceholderColor(p.Subtle)
			rt.mu.Lock()
			rt.captureTitle = title
			rt.mu.Unlock()

			saveLbl := "保存"
			if saving {
				saveLbl = "保存中…"
			}
			saveBtn := linkageChipBtn(c, "noo-cap-save-"+msgID, p, "check", saveLbl, "保存到识海记忆", p.Violet, p.Violet, ui.Hex("#FFFFFF"))
			if saveBtn.Clicked() && !saving {
				if v.client == nil {
					v.store.PushToast("离线模式下无法写入识海", state.ToastWarning, 2500*time.Millisecond)
					return
				}
				rt.mu.Lock()
				rt.captureSaving = true
				rt.mu.Unlock()
				go func(ttl, kd, rm, content string) {
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					if len([]rune(content)) > 4000 {
						content = string([]rune(content)[:4000])
					}
					_, err := v.client.CaptureNoosphereMemory(ctx, api.NoosphereCaptureRequest{
						RealmID: rm,
						Kind:    kd,
						Title:   ttl,
						Content: content,
					})
					rt.mu.Lock()
					rt.captureSaving = false
					if err == nil {
						rt.captureMsgID = ""
					}
					rt.mu.Unlock()
					if err != nil {
						v.store.PushToast("记入识海失败："+err.Error(), state.ToastError, 3*time.Second)
					} else {
						v.store.PushToast("已记入识海："+ttl, state.ToastSuccess, 2500*time.Millisecond)
					}
					v.invalidate()
				}(title, kind, realmID, strings.TrimSpace(body))
			}
			cancelBtn := linkageChipBtn(c, "noo-cap-cancel-"+msgID, p, "x", "取消", "取消", p.CardBg, p.Border, p.Muted)
			if cancelBtn.Clicked() {
				rt.mu.Lock()
				rt.captureMsgID = ""
				rt.mu.Unlock()
			}
		})
}
