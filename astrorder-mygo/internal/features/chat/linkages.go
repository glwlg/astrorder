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

	"github.com/egoist/mygo/style"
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
	runbooks           map[string]*runbookCardState
	probedMtimeKeys    map[string]bool
	activeBatchModal   *activeSQLBatchModal
	activeSingleModal  *activeSQLSingleModal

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
	captureMsgID          string
	captureTitle          string
	captureTitleSig       *ui.Signal[string]
	captureKind           string
	captureRealmID        string
	captureSaving         bool
	captureRealms         []api.NoosphereRealm
	captureRealmsFetching bool

	// Per-message parsed linkages cache (zero regex work while scrolling!)
	msgCache map[string]extractedMessageLinkages
}

func writeLinkageClipboard(_ *linkageRuntime, text string) {
	writeClipboardText(text)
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
	SQLFiles        []messageSQLFileRef
	SQLRunbookSteps []sqlRunbookStep
	EntityChips     []messageEntityChip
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
		runbooks:              make(map[string]*runbookCardState),
		probedMtimeKeys:       make(map[string]bool),
		bastionSelected:       make(map[string]string),
		bastionRuns:           make(map[string]*bastionRunState),
		bastionPendingConfirm: make(map[string]*bastionConfirmState),
		codeWrapOverrides:     make(map[string]bool),
		mermaidShowSource:     make(map[string]bool),
		captureTitleSig:       ui.NewSignal("").OwnedWrite(),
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
		cf := &sqlConfirmState{
			RunKey:         runKey,
			SourceKind:     sourceKind,
			SourceLabel:    sourceLabel,
			SourcePath:     sourcePath,
			SQL:            cleanSQL,
			Target:         *target,
			Classification: cls,
			Detail:         detail,
		}
		rt.dbxPendingConfirm[runKey] = cf
		rt.activeSingleModal = &activeSQLSingleModal{
			RunKey:      runKey,
			SourceKind:  sourceKind,
			SourceLabel: sourceLabel,
			SourcePath:  sourcePath,
			SQL:         cleanSQL,
			Target:      *target,
			Class:       cls,
			Detail:      detail,
			Snap:        snap,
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
	if rt.activeSingleModal != nil && rt.activeSingleModal.RunKey == runKey {
		rt.activeSingleModal = nil
	}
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
				cf := &sqlConfirmState{
					RunKey:         runKey,
					SourceKind:     sourceKind,
					SourceLabel:    sourceLabel,
					SourcePath:     sourcePath,
					SQL:            cleanSQL,
					Target:         tCopy,
					Classification: cls,
					Detail:         confirmErr.Error(),
				}
				rt.dbxPendingConfirm[runKey] = cf
				rt.activeSingleModal = &activeSQLSingleModal{
					RunKey:      runKey,
					SourceKind:  sourceKind,
					SourceLabel: sourceLabel,
					SourcePath:  sourcePath,
					SQL:         cleanSQL,
					Target:      tCopy,
					Class:       cls,
					Detail:      confirmErr.Error(),
					Snap:        snap,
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
			if sourceKind == "file" {
				v.persistSQLFileRunOutcome(snap, *target, sourcePath, sourceLabel, nil, err.Error(), 0)
			}
			v.invalidate()
			return
		}

		resCopy := res
		cur.Result = &resCopy
		cur.Err = ""
		if !resCopy.OK && resCopy.Error != "" {
			cur.Err = resCopy.Error
		}
		finalErr := cur.Err
		if sourceKind == "file" {
			if resCopy.OK && resCopy.Error == "" {
				rt.dbxFileStatus[runKey] = "ok"
			} else {
				rt.dbxFileStatus[runKey] = "err"
			}
		}
		rt.mu.Unlock()
		if sourceKind == "file" {
			v.persistSQLFileRunOutcome(snap, *target, sourcePath, sourceLabel, &resCopy, finalErr, 0)
		}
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

func (v *View) openSQLInDBX(title, sqlText string) {
	t := strings.TrimSpace(title)
	if t == "" {
		t = buildSQLSnippetFilename(sqlText, shortHashHex(sqlText))
	}
	v.store.Update(func(st *state.State) {
		st.Sidecar.SelectedFilePath = dbxSQLHandoffPrefix + t
		st.Sidecar.SelectedFileContent = strings.TrimSpace(sqlText)
	})
	v.openSidecar(sidecarTabDBX)
	v.store.PushToast("正在将 "+t+" 写入右侧 DBX…", state.ToastInfo, 1600*time.Millisecond)
}

func (v *View) openSQLFileInDBX(snap viewSnapshot, fullPath, fileName string) {
	name := strings.TrimSpace(fileName)
	if name == "" {
		name = baseNameOfPath(fullPath)
	}
	if v.client == nil {
		v.openSQLInDBX(name, "-- SQL 文件："+fullPath)
		return
	}
	v.store.PushToast("正在读取 "+name+" 并写入右侧 DBX…", state.ToastInfo, 1600*time.Millisecond)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		sqlText, err := v.client.ReadFile(ctx, fullPath, snap.Session.ID, snap.Session.ConnectionID)
		if err != nil {
			v.store.PushToast("读取 SQL 文件失败："+err.Error(), state.ToastError, 3*time.Second)
			v.invalidate()
			return
		}
		if strings.TrimSpace(sqlText) == "" {
			v.store.PushToast(name+" 内容为空", state.ToastWarning, 2500*time.Millisecond)
			v.invalidate()
			return
		}
		v.openSQLInDBX(name, sqlText)
		v.invalidate()
	}()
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

func (v *View) fillBastionTerminal(sess api.BastionSessionSummary, rawCode string) {
	cmd := StripShellPromptPrefix(rawCode)
	if cmd == "" {
		return
	}
	v.openSidecar(sidecarTabBastion)
	if v.client == nil {
		writeLinkageClipboard(linkagesFor(v), cmd)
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

func (v *View) appendQuoteToComposer(text string) {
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
	v.focusComposerInput()
	v.store.PushToast("已引用到输入框", state.ToastInfo, 2*time.Second)
	v.invalidate()
}

func (v *View) sendTextDirectlyToSession(text string) {
	v.submitDirectText(text)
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

	v.mdOpts.OnLink = func(dest string) bool {
		trimmed := strings.TrimSpace(dest)
		if strings.HasPrefix(trimmed, "#") {
			// Let MyGo 1.0 ui/markdown scroll natively to heading/HTML anchors.
			return false
		}
		if !isSafeMarkdownLinkURL(trimmed) {
			return true
		}
		if v.handleInAppLink(trimmed) {
			return true
		}
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
			v.openExternalURLWithFeedback(trimmed)
			return true
		}
		cleanPath, line, endLine := parseLocalFileHrefWithLine(trimmed)
		if cleanPath == "" {
			v.openSidecar(state.SidecarFiles)
			return true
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
				return true
			}
			v.openSidecarForPathAtLine(fullPath, 0, 0)
			return true
		}
		v.openSidecarForPathAtLine(cleanPath, line, endLine)
		return true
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
				m.Item("在侧栏 GitLab CI 打开").OnClick(func() {
					v.openSidecar(sidecarTabGitLab)
				})
			}
			m.Item("在默认浏览器中打开").OnClick(func() {
				v.openExternalURLWithFeedback(trimmed)
			})
			m.Item("复制链接").OnClick(func() {
				writeLinkageClipboard(linkagesFor(v), trimmed)
				v.store.PushToast("已复制链接", state.ToastSuccess, 2*time.Second)
			})
			m.EditItems()
			return
		}
		cleanPath, line, endLine := parseLocalFileHrefWithLine(trimmed)
		if cleanPath != "" {
			curSnap := v.snapshot()
			fullPath := resolveInlinePathWithWorkspace(cleanPath, curSnap.Session.Workspace)
			if IsSQLFilePath(fullPath) && v.store.IsPluginEnabled("dbx-viewer") {
				m.Item("原地执行 SQL").OnClick(func() {
					rt := linkagesFor(v)
					v.triggerDBXSQLFileRun(rt, curSnap, fullPath, cleanPath)
				})
				m.Item("在 DBX 数据库工具中打开").OnClick(func() {
					v.openSQLFileInDBX(curSnap, fullPath, baseNameOfPath(fullPath))
				})
			}
			meta := classifyFileChip(baseNameOfPath(fullPath), "")
			if meta.SidecarTab == state.SidecarPreview {
				m.Item("在侧栏预览打开").OnClick(func() {
					v.openSidecarForPathAtLine(fullPath, 0, 0)
				})
			}
			m.Item("复制文件").OnClick(func() {
				v.copyFileLinkToClipboard(curSnap, fullPath)
			})
			m.Item("在右侧代码编辑器打开").OnClick(func() {
				if line > 0 {
					sidecar.QueuePendingLineJump(cleanPath, line, endLine)
					if fullPath != "" && fullPath != cleanPath {
						sidecar.QueuePendingLineJump(fullPath, line, endLine)
					}
				}
				v.store.Update(func(st *state.State) {
					if st.Sidecar.SelectedFilePath != cleanPath {
						st.Sidecar.SelectedFileContent = ""
					}
					st.Sidecar.SelectedFilePath = cleanPath
					st.Sidecar.Error = ""
				})
				v.openSidecar(state.SidecarFiles)
			})
			m.Item("用系统默认应用打开").OnClick(func() {
				v.openFileLinkWithSystemApp(curSnap, fullPath, "open")
			})
			m.Item("在文件管理器中显示").OnClick(func() {
				v.openFileLinkWithSystemApp(curSnap, fullPath, "reveal")
			})
			m.Item("下载到本地").OnClick(func() {
				v.downloadFileLink(curSnap, fullPath)
			})
			m.Item("复制文件路径").OnClick(func() {
				writeLinkageClipboard(linkagesFor(v), fullPath)
				v.store.PushToast("已复制路径", state.ToastSuccess, 2*time.Second)
			})
			m.Separator()
		}
		m.EditItems()
	}

	v.mdOpts.CodeBlock = func(b *markdown.CodeBlockView) {
		v.renderMarkdownCodeBlock(b)
	}
}

// --- Braun ET66 Enhanced Code Block Renderer (SQL / Bastion / Mermaid / Artifacts / Diff) ---

func (v *View) renderMarkdownCodeBlock(b *markdown.CodeBlockView) {
	if b == nil {
		return
	}
	lang := strings.ToLower(strings.TrimSpace(b.Language))
	sourceLine := b.SourceLine()
	seq := v.codeBlockSeq.Add(1)
	mountKey := fmt.Sprintf("cb-%d-%d", sourceLine, seq)
	rt := linkagesFor(v)

	computeKeys := func(code string) (blockHash, stableKey, sqlRunKey string) {
		blockHash = shortHashHex(lang + "\x00" + code)
		stableKey = fmt.Sprintf("cb-%s-%d", blockHash, sourceLine)
		sqlRunKey = "snippet:" + shortHashHex(strings.TrimSpace(strings.ReplaceAll(code, "\r\n", "\n")))
		return
	}

	// Lazily hydrate DBX / Bastion metadata once the code fence closes.
	ui.Watch(func() bool {
		_ = v.store.PluginsSig().Get()
		return !b.Open()
	}, func(closed, _ bool) {
		if !closed {
			return
		}
		if IsSQLLanguage(lang) && v.store.IsPluginEnabled("dbx-viewer") {
			v.ensureDBXHydrated(rt, false)
		}
		if IsShellLanguage(lang) && v.store.IsPluginEnabled("bastion-ssh") {
			v.ensureBastionHydrated(rt)
		}
	})

	wrappedSig := ui.NewSignal(false).OwnedWrite()
	mermaidShowSourceSig := ui.NewSignal(false).OwnedWrite()
	isMermaidMemo := ui.NewMemo(func() bool {
		if b.Open() {
			return false
		}
		return IsMermaidBlock(lang, b.Code())
	})

	// 1. Mermaid diagram block gets its own Braun Diagram Card once its closing fence arrives;
	// while streaming (or for all non-Mermaid languages), show the enhanced Braun Code Card.
	ui.Show(isMermaidMemo, func() {
		v.renderMermaidCodeCard(rt, mountKey, b, mermaidShowSourceSig, computeKeys)
	}, func() {
		langBadge := strings.ToUpper(lang)
		if langBadge == "" {
			langBadge = "CODE"
		}
		isDiff := lang == "diff" || lang == "patch"

		ui.Column().Key("code-card-"+mountKey).
			Style(
				style.Width(style.Percent(100)),
				style.Radius(10),
				style.Background(func() style.Color { return theme.For(v.store.DarkSig().Get()).CodeBg }),
				style.BorderWidth(1),
				style.BorderColor(func() style.Color { return theme.For(v.store.DarkSig().Get()).CodeBorder }),
				style.Overflow(style.Clip),
			).
			Children(func() {
				// Braun ET66 Header Toolbar
				ui.Row().Key("code-hdr-"+mountKey).
					Style(
						style.Width(style.Percent(100)),
						style.Padding(6, 10),
						style.Gap(6),
						style.Align(style.Center),
						style.Wrap(true),
						style.Background(func() style.Color { return theme.For(v.store.DarkSig().Get()).CardActive }),
						style.BorderColor(func() style.Color { return theme.For(v.store.DarkSig().Get()).CodeBorder }),
						style.BorderWidth(0, 0, 1, 0),
					).
					Children(func() {
						// Language badge (reacts to theme, plugins & closed artifact detection)
						ui.Dynamic(func() {
							p := theme.For(v.store.DarkSig().Get())
							_ = v.store.PluginsSig().Get()
							open := b.Open()
							code := ""
							if !open && (lang == "xml" || lang == "json" || lang == "html" || lang == "htm" || lang == "svg" || lang == "drawio" || lang == "mxfile" || lang == "excalidraw") {
								code = b.Code()
							}
							isSQL := IsSQLLanguage(lang) && v.store.IsPluginEnabled("dbx-viewer")
							isShell := IsShellLanguage(lang) && v.store.IsPluginEnabled("bastion-ssh")
							_, _, isArtifact := ArtifactBlockKind(lang, code)

							ui.Row().Style(style.Gap(5), style.Align(style.Center), style.NoShrink(true)).Children(func() {
								if isSQL {
									svgIcon("database", 12.5, p.Emerald)
								} else if isShell {
									svgIcon("terminal", 12.5, p.Orange)
								} else if isArtifact {
									svgIcon("eye", 12.5, p.Violet)
								} else if isDiff {
									svgIcon("file-diff", 12.5, p.Amber)
								}
								ui.Text(langBadge).
									Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(700), style.TextColor(p.Muted), style.SingleLine(true))
							})
						})

						ui.Spacer()

						// Context-sensitive DBX SQL / Bastion SSH / Artifact / Diff action chips
						ui.Dynamic(func() {
							p := theme.For(v.store.DarkSig().Get())
							_ = v.store.PluginsSig().Get()
							_ = v.store.ActiveSessionSig().Get()
							v.linkagesRev.Track()

							open := b.Open()
							if open {
								return
							}
							code := b.Code()
							snap := v.snapshot()
							blockHash, stableKey, sqlRunKey := computeKeys(code)

							isSQL := IsSQLLanguage(lang) && v.store.IsPluginEnabled("dbx-viewer")
							isShell := IsShellLanguage(lang) && v.store.IsPluginEnabled("bastion-ssh")
							artKind, artTitle, isArtifact := ArtifactBlockKind(lang, code)

							var sqlRun *sqlRunState
							var bastionRun *bastionRunState
							rt.mu.RLock()
							if r := rt.dbxRuns[sqlRunKey]; r != nil {
								cp := *r
								sqlRun = &cp
							}
							sqlPickerOpen := rt.dbxSelectorOpenKey == sqlRunKey
							if br := rt.bastionRuns[stableKey]; br != nil {
								cp := *br
								bastionRun = &cp
							}
							bastionSelID := rt.bastionSelected[stableKey]
							rt.mu.RUnlock()

							var dbxTargets []api.DBXProjectTarget
							var activeDBX *api.DBXProjectTarget
							var dbxBound bool
							if isSQL {
								dbxTargets, activeDBX, dbxBound = resolveDBXTargets(rt, snap)
							}

							var activeBastion *api.BastionSessionSummary
							if isShell {
								bastionSessions := resolveBastionSessionsForChat(rt, snap)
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
								targetAttrs := []style.Attr{
									style.Height(24),
									style.Padding(0, 8),
									style.Gap(5),
									style.Align(style.Center),
									style.Radius(6),
									style.Background(tBg),
									style.BorderWidth(1),
									style.BorderColor(tBorder),
									style.Cursor(style.CursorPointer),
									style.NoShrink(true),
								}
								if !isProd && !sqlPickerOpen {
									targetAttrs = append(targetAttrs, style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)))
								}
								targetBtn := ui.Row().Key("sql-target-" + mountKey).
									Style(targetAttrs...).Tooltip("切换或绑定 DBX 目标数据库").
									Label("目标数据库 " + targetLabel)
								targetBtn.Children(func() {
									svgIcon("database", 11.5, tInk)
									ui.Text(targetLabel).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(tInk), style.SingleLine(true), style.MaxWidth(240), style.Ellipsis("…"))
									if isProd {
										ui.Box().Style(style.Padding(0.5, 4), style.Radius(4), style.Background(p.Red), style.NoShrink(true)).Children(func() {
											ui.Text("PROD").Style(style.Font("monospace"), style.FontSize(9), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
										})
									}
									svgIcon("chevron-down", 10.5, p.Muted)
								})
								targetBtn.OnClick(func() {
									v.ensureDBXHydrated(rt, !dbxBound && len(dbxTargets) == 0)
									rt.mu.Lock()
									if rt.dbxSelectorOpenKey == sqlRunKey {
										rt.dbxSelectorOpenKey = ""
									} else {
										rt.dbxSelectorOpenKey = sqlRunKey
									}
									rt.mu.Unlock()
									v.linkagesRev.Bump()
								})

								if sqlRun != nil && sqlRun.Running {
									cancelBtn := linkageChipBtn("sql-cancel-"+mountKey, p, "stop", "取消", "取消正在执行的 SQL 查询", p.RedSoft, p.Red, p.Red)
									cancelBtn.OnClick(func() {
										v.cancelDBXSQLRun(rt, sqlRunKey)
									})
								} else {
									runBg, runBorder, runInk := p.Orange, p.Orange, style.Hex("#FFFFFF")
									if isProd {
										runBg, runBorder = p.Red, p.Red
									}
									runBtn := linkageChipBtn("sql-run-"+mountKey, p, "play", "执行 SQL", "通过 DBX 原地执行此 SQL（只读一键直出，写入/DDL 自动二次确认）", runBg, runBorder, runInk)
									runBtn.OnClick(func() {
										v.triggerDBXSQLRun(rt, snap, sqlRunKey, code, "snippet", buildSQLSnippetFilename(code, blockHash), "", activeDBX, false)
									})
								}

								dbxOpenBtn := linkageChipBtn("sql-open-dbx-"+mountKey, p, "database", "在 DBX 打开", "在右侧 DBX 数据库工作台打开此 SQL", p.CardBg, p.Border, p.Ink)
								dbxOpenBtn.OnClick(func() {
									v.openSQLInDBX(buildSQLSnippetFilename(code, blockHash), code)
								})
							}

							// --- Bastion SSH Shell Execution Controls ---
							if isShell {
								if activeBastion != nil {
									dangerous := IsDangerousShellCommand(StripShellPromptPrefix(code))
									if bastionRun != nil && bastionRun.Running {
										stopBtn := linkageChipBtn("bastion-stop-"+mountKey, p, "stop", "停止 (Ctrl+C)", "发送 Ctrl+C 中断远程命令", p.RedSoft, p.Red, p.Red)
										sid := activeBastion.ID
										stopBtn.OnClick(func() {
											if v.client == nil {
												return
											}
											go func() {
												ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
												defer cancel()
												_ = v.client.InterruptBastionSession(ctx, sid)
											}()
										})
									} else {
										lbl := "执行 (" + truncateRunesEllipsis(activeBastion.Title, 18) + ")"
										bg, bd, ink := p.EmeraldSoft, p.Emerald.Alpha(0.45), p.Emerald
										if dangerous {
											lbl = "确认执行 (" + truncateRunesEllipsis(activeBastion.Title, 16) + ")"
											bg, bd, ink = p.RedSoft, p.Red.Alpha(0.5), p.Red
										}
										execBtn := linkageChipBtn("bastion-exec-"+mountKey, p, "play", lbl, "在 SSH 桥接终端执行并捕获输出", bg, bd, ink)
										bsCopy := *activeBastion
										execBtn.OnClick(func() {
											v.triggerBastionShellRun(rt, stableKey, bsCopy, code, false)
										})
									}
									fillBtn := linkageChipBtn("bastion-fill-"+mountKey, p, "terminal", "填到终端", "仅填入右侧 SSH 桥接终端输入框，不自动回车", p.CardBg, p.Border, p.Muted)
									bsCopy := *activeBastion
									fillBtn.OnClick(func() {
										v.fillBastionTerminal(bsCopy, code)
									})
								} else {
									openSSHBtn := linkageChipBtn("bastion-open-"+mountKey, p, "terminal", "SSH 桥接", "打开右侧 SSH 桥接终端", p.CardBg, p.Border, p.Muted)
									openSSHBtn.OnClick(func() {
										v.openSidecar(sidecarTabBastion)
									})
								}
							}

							// --- Inline Artifact Preview (HTML / SVG / Draw.io / Excalidraw) ---
							if isArtifact {
								lbl := "预览"
								if artKind == "drawio" || artKind == "excalidraw" {
									lbl = "打开编辑器"
								}
								prevBtn := linkageChipBtn("art-prev-"+mountKey, p, "eye", lbl, "在右侧工作台预览/编辑 "+artTitle, p.VioletSoft, p.Violet.Alpha(0.4), p.Violet)
								prevBtn.OnClick(func() {
									v.openInlineArtifactInSidecar(artKind, artTitle, code)
								})
							}

							// --- Diff / Patch Sidecar Changes ---
							if isDiff {
								chgBtn := linkageChipBtn("diff-changes-"+mountKey, p, "file-diff", "工作区变更", "在右侧变更面板查看 Git Diff", p.AmberSoft, p.Amber.Alpha(0.4), p.Amber)
								chgBtn.OnClick(func() {
									v.openSidecar(state.SidecarChanges)
								})
							}
						})

						// Universal Quote + Wrap/Scroll toggle (never rebuilt by DBX/Bastion/streaming updates)
						ui.Dynamic(func() {
							p := theme.For(v.store.DarkSig().Get())
							wrapped := wrappedSig.Get()

							quoteBtn := linkageChipBtn("cb-quote-"+mountKey, p, "chat", "引用", "引用此代码块到输入框", p.CardBg, p.Border, p.Muted)
							quoteBtn.OnClick(func() {
								curCode := ui.Untrack(b.Code)
								v.appendQuoteToComposer(fmt.Sprintf("```%s\n%s\n```", lang, strings.TrimSpace(curCode)))
							})

							wrapLbl := "换行"
							if wrapped {
								wrapLbl = "滚动"
							}
							wrapBtn := linkageChipBtn("cb-wrap-"+mountKey, p, "", wrapLbl, "切换代码换行/横向滚动", p.CardBg, p.Border, p.Muted)
							wrapBtn.OnClick(func() {
								next := !wrappedSig.Peek()
								wrappedSig.Set(next)
								curCode := ui.Untrack(b.Code)
								_, stableKey, _ := computeKeys(curCode)
								rt.mu.Lock()
								rt.codeWrapOverrides[stableKey] = next
								rt.mu.Unlock()
							})
						})

						// Native MyGo 1.0 CopyButton (automatically disables while b.Open() and shows 2s feedback)
						b.CopyButton()
					})

				// Dynamic Top Panels: DBX Target Selector / SQL Confirm Banner / Bastion Confirm Banner
				ui.Dynamic(func() {
					p := theme.For(v.store.DarkSig().Get())
					_ = v.store.PluginsSig().Get()
					_ = v.store.ActiveSessionSig().Get()
					v.linkagesRev.Track()

					if b.Open() {
						return
					}
					code := b.Code()
					snap := v.snapshot()
					_, stableKey, sqlRunKey := computeKeys(code)

					isSQL := IsSQLLanguage(lang) && v.store.IsPluginEnabled("dbx-viewer")
					isShell := IsShellLanguage(lang) && v.store.IsPluginEnabled("bastion-ssh")

					var sqlConfirm *sqlConfirmState
					var bastionConfirm *bastionConfirmState
					var singleActive bool
					rt.mu.RLock()
					sqlPickerOpen := rt.dbxSelectorOpenKey == sqlRunKey
					if cf := rt.dbxPendingConfirm[sqlRunKey]; cf != nil {
						cp := *cf
						sqlConfirm = &cp
						singleActive = rt.activeSingleModal != nil && rt.activeSingleModal.RunKey == cf.RunKey
					}
					if bc := rt.bastionPendingConfirm[stableKey]; bc != nil {
						cp := *bc
						bastionConfirm = &cp
					}
					rt.mu.RUnlock()

					if isSQL && sqlPickerOpen {
						dbxTargets, activeDBX, dbxBound := resolveDBXTargets(rt, snap)
						v.renderDBXTargetSelectorPanel(p, rt, snap, sqlRunKey, dbxTargets, activeDBX, dbxBound)
					}

					// SQL Write/DDL/PROD Safety Confirmation now opens as centered SqlExecuteConfirmModal
					// on ui.Overlay; suppress duplicate inline banner while the modal is active.
					if isSQL && sqlConfirm != nil && !singleActive {
						v.renderSQLConfirmBanner(p, rt, snap, sqlConfirm)
					}

					// Inline Bastion Dangerous Command Confirmation Guard
					if isShell && bastionConfirm != nil {
						v.renderBastionConfirmBanner(p, rt, bastionConfirm)
					}
				})

				// Syntax-highlighted Code Body from MyGo markdown engine.
				// Switching wrappedSig swaps WrapCode around b.Body() so BOTH wrap and horizontal-scroll
				// modes preserve syntax highlighting and ShareSelection + markdown.CopyData compatibility.
				ui.Column().Key("code-body-"+mountKey).Style(style.Width(style.Percent(100)), style.Padding(4, 6)).Children(func() {
					ui.Show(wrappedSig, func() {
						prev := v.mdOpts.WrapCode
						v.mdOpts.WrapCode = true
						b.Body()
						v.mdOpts.WrapCode = prev
					}, func() {
						prev := v.mdOpts.WrapCode
						v.mdOpts.WrapCode = false
						b.Body()
						v.mdOpts.WrapCode = prev
					})
				})

				// Dynamic Bottom Panels: Inline DBX SQL Result Card / Bastion SSH Output Card
				ui.Dynamic(func() {
					p := theme.For(v.store.DarkSig().Get())
					_ = v.store.PluginsSig().Get()
					_ = v.store.ActiveSessionSig().Get()
					v.linkagesRev.Track()

					if b.Open() {
						return
					}
					code := b.Code()
					snap := v.snapshot()
					_, stableKey, sqlRunKey := computeKeys(code)

					isSQL := IsSQLLanguage(lang) && v.store.IsPluginEnabled("dbx-viewer")
					isShell := IsShellLanguage(lang) && v.store.IsPluginEnabled("bastion-ssh")

					var sqlRun *sqlRunState
					var bastionRun *bastionRunState
					rt.mu.RLock()
					if r := rt.dbxRuns[sqlRunKey]; r != nil {
						cp := *r
						sqlRun = &cp
					}
					if br := rt.bastionRuns[stableKey]; br != nil {
						cp := *br
						bastionRun = &cp
					}
					rt.mu.RUnlock()

					if isSQL && sqlRun != nil {
						v.renderInlineSQLResultCard(p, rt, snap, sqlRun)
					}
					if isShell && bastionRun != nil {
						v.renderBastionResultCard(p, rt, bastionRun)
					}
				})
			})
	})
}

func linkageChipBtn(key string, p theme.Palette, iconName, label, tip string, bg, border, ink style.Color) ui.Element {
	attrs := []style.Attr{
		style.Height(24),
		style.Padding(0, 7),
		style.Gap(4),
		style.Align(style.Center),
		style.Radius(6),
		style.Background(bg),
		style.BorderWidth(1),
		style.BorderColor(border),
		style.Cursor(style.CursorPointer),
		style.NoShrink(true),
	}
	if bg == p.CardBg {
		attrs = append(attrs, style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)))
	}
	btn := ui.Row().Key(key).Style(attrs...).Tooltip(tip).Label(label)
	btn.Children(func() {
		if iconName != "" {
			svgIcon(iconName, 11.5, ink)
		}
		if label != "" {
			ui.Text(label).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(ink), style.SingleLine(true))
		}
	})
	return btn
}

func (v *View) renderDBXTargetSelectorPanel(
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

	ui.Column().Key("dbx-picker-"+runKey).
		Style(style.Width(style.Percent(100)), style.Padding(8, 10), style.Gap(6), style.Background(p.CardBg), style.BorderColor(p.Border), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6)).Children(func() {
				hdr := "本项目已绑定数据库"
				if !fromBinding {
					hdr = "可用 DBX 连接（未绑定项目默认库，可直接选用或一键绑定）"
				}
				ui.Text(hdr).Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.Muted), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				if loading {
					theme.LiveSpinner(p, 11)
				}
				refBtn := linkageChipBtn("dbx-ref-"+runKey, p, "refresh", "刷新", "重新拉取 DBX 绑定与连接列表", p.CardBg, p.Border, p.Muted)
				refBtn.OnClick(func() {
					v.ensureDBXHydrated(rt, true)
				})
				closeBtn := linkageChipBtn("dbx-pick-close-"+runKey, p, "x", "", "关闭选择面板", p.CardBg, p.Border, p.Muted)
				closeBtn.OnClick(func() {
					rt.mu.Lock()
					rt.dbxSelectorOpenKey = ""
					rt.mu.Unlock()
					v.linkagesRev.Bump()
				})
			})

			if lastErr != "" {
				ui.Text("连接 DBX 失败："+lastErr).Style(style.FontSize(11), style.TextColor(p.Red))
			}
			if len(targets) == 0 && !loading {
				ui.Text("暂未检测到 DBX 数据库连接，请先在右侧「数据库」工作台配置连接后点击刷新。").Style(style.FontSize(11.5), style.TextColor(p.Subtle))
			}

			for idx, t := range targets {
				t := t
				isSel := active != nil && active.ID == t.ID
				rowBg := p.CardBg
				if isSel {
					rowBg = p.OrangeSoft
				}
				rowAttrs := []style.Attr{
					style.Width(style.Percent(100)),
					style.Padding(5, 8),
					style.Gap(6),
					style.Align(style.Center),
					style.Radius(6),
					style.Background(rowBg),
					style.BorderWidth(1),
					style.BorderColor(p.Border),
					style.Cursor(style.CursorPointer),
				}
				if !isSel {
					rowAttrs = append(rowAttrs, style.Hover(style.Background(p.CardHover)))
				}
				row := ui.Row().Key(fmt.Sprintf("dbx-opt-%s-%d", runKey, idx)).
					Style(rowAttrs...).
					Label("选择目标 " + t.FormatLabel())
				row.Children(func() {
					if isSel {
						svgIcon("check", 12, p.Orange)
					} else {
						svgIcon("database", 12, p.Muted)
					}
					ui.Text(t.FormatLabel()).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
					if t.DBType != "" {
						ui.Box().Style(style.Padding(1, 5), style.Radius(4), style.Background(p.WellBg), style.NoShrink(true)).Children(func() {
							ui.Text(strings.ToUpper(t.DBType)).Style(style.Font("monospace"), style.FontSize(9.5), style.TextColor(p.Muted), style.SingleLine(true))
						})
					}
					if t.IsProd {
						ui.Box().Style(style.Padding(1, 5), style.Radius(4), style.Background(p.Red), style.NoShrink(true)).Children(func() {
							ui.Text("PROD").Style(style.Font("monospace"), style.FontSize(9.5), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
						})
					}
					if !fromBinding && v.client != nil {
						bindBtn := linkageChipBtn(fmt.Sprintf("dbx-bind-%s-%d", runKey, idx), p, "", "设为项目默认", "保存为当前项目的默认 DBX 数据库绑定", p.CardBg, p.Border, p.Blue)
						bindBtn.OnClick(func() {
							v.bindDBXTargetToProject(rt, snap, t)
						})
					}
				})
				row.OnClick(func() {
					rt.mu.Lock()
					rt.dbxTargetOverride[snap.SessionKey] = t.ID
					rt.dbxSelectorOpenKey = ""
					rt.mu.Unlock()
					v.linkagesRev.Bump()
				})
			}
		})
}

func (v *View) renderSQLConfirmBanner(p theme.Palette, rt *linkageRuntime, snap viewSnapshot, conf *sqlConfirmState) {
	isHigh := conf.Target.IsProd || conf.Classification.RiskLevel == "destructive"
	bg, border, accent := p.AmberSoft, p.Amber.Alpha(0.55), p.Amber
	if isHigh {
		bg, border, accent = p.RedSoft, p.Red.Alpha(0.55), p.Red
	}
	riskBadge := "WRITE"
	if conf.Classification.RiskLevel == "destructive" {
		riskBadge = "DESTRUCTIVE"
	}

	ui.Column().Key("sql-confirm-"+conf.RunKey).
		Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Gap(6), style.Background(bg), style.BorderColor(border), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6), style.Wrap(true)).Children(func() {
				svgIcon("alert-triangle", 14, accent)
				ui.Text("安全确认：写入 / DDL SQL 执行保护").Style(style.FontSize(12), style.FontWeight(700), style.TextColor(accent), style.SingleLine(true))
				ui.Box().Style(style.Padding(1, 6), style.Radius(4), style.Background(accent), style.NoShrink(true)).Children(func() {
					ui.Text(riskBadge).Style(style.Font("monospace"), style.FontSize(9.5), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
				})
				if conf.Target.IsProd {
					ui.Box().Style(style.Padding(1, 6), style.Radius(4), style.Background(p.Red), style.NoShrink(true)).Children(func() {
						ui.Text("PROD").Style(style.Font("monospace"), style.FontSize(9.5), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
					})
				}
				ui.Text("目标："+conf.Target.FormatLabel()).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Ink), style.SingleLine(true))
			})

			if conf.Detail != "" {
				ui.Text(conf.Detail).Style(style.FontSize(11.5), style.TextColor(p.Ink))
			}
			for _, warn := range conf.Classification.Warnings {
				ui.Text("• "+warn).Style(style.FontSize(11), style.TextColor(accent))
			}

			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Padding(2, 0, 0, 0)).Children(func() {
				cancelBtn := linkageChipBtn("sql-conf-cancel-"+conf.RunKey, p, "x", "取消", "放弃本次执行", p.CardBg, p.Border, p.Ink)
				cancelBtn.OnClick(func() {
					rt.mu.Lock()
					delete(rt.dbxPendingConfirm, conf.RunKey)
					rt.mu.Unlock()
					v.linkagesRev.Bump()
				})
				confirmBtn := linkageChipBtn("sql-conf-go-"+conf.RunKey, p, "play", "确认执行", "已核对 SQL 与目标库，立即执行", accent, accent, style.Hex("#FFFFFF"))
				confirmBtn.OnClick(func() {
					tCopy := conf.Target
					v.triggerDBXSQLRun(rt, snap, conf.RunKey, conf.SQL, conf.SourceKind, conf.SourceLabel, conf.SourcePath, &tCopy, true)
				})
				dbxBtn := linkageChipBtn("sql-conf-dbx-"+conf.RunKey, p, "database", "改在 DBX 检查", "打开右侧 DBX 数据库工作台手动检查", p.CardBg, p.Border, p.Muted)
				dbxBtn.OnClick(func() {
					v.openSQLInDBX(conf.SourceLabel, conf.SQL)
				})
			})
		})
}

func (v *View) renderInlineSQLResultCard(p theme.Palette, rt *linkageRuntime, snap viewSnapshot, run *sqlRunState) {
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

	ui.Column().Key("sql-res-"+run.ID).
		Style(style.Width(style.Percent(100)), style.Background(p.CardBg), style.BorderColor(p.Border), style.BorderWidth(1, 0, 0, 0)).
		Children(func() {
			// Result status header
			ui.Row().
				Style(style.Width(style.Percent(100)), style.Padding(6, 10), style.Gap(7), style.Align(style.Center), style.Wrap(true), style.Background(p.CardActive), style.BorderColor(p.Border), style.BorderWidth(0, 0, 1, 0)).
				Children(func() {
					switch {
					case run.Running:
						ui.Row().Style(style.Padding(1.5, 7), style.Gap(5), style.Radius(99), style.Background(p.BlueSoft), style.Align(style.Center), style.NoShrink(true)).Children(func() {
							theme.LiveSpinner(p, 10.5)
							ui.Text("执行中…").Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(p.Blue), style.SingleLine(true))
						})
					case isErr:
						ui.Row().Style(style.Padding(1.5, 7), style.Gap(4), style.Radius(99), style.Background(p.RedSoft), style.Align(style.Center), style.NoShrink(true)).Children(func() {
							svgIcon("x-circle", 11, p.Red)
							ui.Text("执行失败").Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(p.Red), style.SingleLine(true))
						})
					default:
						ui.Row().Style(style.Padding(1.5, 7), style.Gap(4), style.Radius(99), style.Background(p.EmeraldSoft), style.Align(style.Center), style.NoShrink(true)).Children(func() {
							svgIcon("check", 11, p.Emerald)
							ui.Text("执行成功").Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(p.Emerald), style.SingleLine(true))
						})
					}

					ui.Text(run.Target.FormatLabel()).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true))
					if isProd {
						ui.Box().Style(style.Padding(0.5, 4), style.Radius(4), style.Background(p.Red), style.NoShrink(true)).Children(func() {
							ui.Text("PROD").Style(style.Font("monospace"), style.FontSize(9), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
						})
					}
					if res != nil && !run.Running {
						ui.Text("·").Style(style.FontSize(11), style.TextColor(p.Subtle), style.SingleLine(true))
						ui.Textf("%d ms", res.TotalElapsedMs).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Subtle), style.SingleLine(true))
						if len(stmts) > 0 {
							ui.Text("·").Style(style.FontSize(11), style.TextColor(p.Subtle), style.SingleLine(true))
							rowText := fmt.Sprintf("%d 行", totalRows)
							if res.Truncated {
								rowText += "（已截断）"
							}
							ui.Text(rowText).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Subtle), style.SingleLine(true))
						}
					}

					ui.Spacer()

					if run.Running {
						cBtn := linkageChipBtn("sql-res-cancel-"+run.ID, p, "stop", "取消", "取消执行", p.RedSoft, p.Red, p.Red)
						cBtn.OnClick(func() {
							v.cancelDBXSQLRun(rt, run.ID)
						})
					}
					foldLbl := "收起"
					if run.Collapsed {
						foldLbl = "展开"
					}
					fBtn := linkageChipBtn("sql-res-fold-"+run.ID, p, "", foldLbl, "展开或收起执行结果", p.CardBg, p.Border, p.Muted)
					fBtn.OnClick(func() {
						rt.mu.Lock()
						if cur := rt.dbxRuns[run.ID]; cur != nil {
							cur.Collapsed = !cur.Collapsed
						}
						rt.mu.Unlock()
						v.linkagesRev.Bump()
					})
					xBtn := linkageChipBtn("sql-res-close-"+run.ID, p, "x", "", "关闭结果卡片", p.CardBg, p.Border, p.Muted)
					xBtn.OnClick(func() {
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
						v.linkagesRev.Bump()
					})
				})

			if run.Collapsed {
				return
			}

			if run.Running {
				ui.Box().Style(style.Width(style.Percent(100)), style.Padding(12, 14)).Children(func() {
					ui.Text("正在通过 DBX 执行查询，请稍候…").Style(style.FontSize(12), style.TextColor(p.Muted))
				})
				return
			}

			// Multi-statement tab selector
			if len(stmts) > 1 {
				ui.Row().Style(style.Width(style.Percent(100)), style.Padding(5, 10), style.Gap(5), style.Wrap(true), style.BorderColor(p.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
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
						tb := linkageChipBtn(fmt.Sprintf("sql-stmt-%s-%d", run.ID, idx), p, "", lbl, "", bg, bd, ink)
						tb.OnClick(func() {
							rt.mu.Lock()
							if cur := rt.dbxRuns[run.ID]; cur != nil {
								cur.ActiveStmt = idx
							}
							rt.mu.Unlock()
							v.linkagesRev.Bump()
						})
					}
				})
			}

			// Body: error banner OR tabular grid OR affected rows summary
			switch {
			case run.Err != "":
				ui.Row().Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Gap(8), style.Background(p.RedSoft), style.Align(style.Start)).Children(func() {
					svgIcon("alert-triangle", 14, p.Red)
					ui.Text(run.Err).Style(style.Font("monospace"), style.FontSize(11.5), style.LineHeight(1.45), style.TextColor(p.Red), style.Grow(1)).Selectable()
				})
			case curStmt != nil && curStmt.Error != "":
				ui.Row().Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Gap(8), style.Background(p.RedSoft), style.Align(style.Start)).Children(func() {
					svgIcon("alert-triangle", 14, p.Red)
					ui.Text(curStmt.Error).Style(style.Font("monospace"), style.FontSize(11.5), style.LineHeight(1.45), style.TextColor(p.Red), style.Grow(1)).Selectable()
				})
			case res != nil && !res.OK && res.Error != "":
				ui.Row().Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Gap(8), style.Background(p.RedSoft), style.Align(style.Start)).Children(func() {
					svgIcon("alert-triangle", 14, p.Red)
					ui.Text(res.Error).Style(style.Font("monospace"), style.FontSize(11.5), style.LineHeight(1.45), style.TextColor(p.Red), style.Grow(1)).Selectable()
				})
			case curStmt != nil && len(curStmt.Columns) > 0:
				v.renderSQLTabularGrid(p, run.ID, *curStmt)
			default:
				summary := "执行成功，无返回结果集。"
				if curStmt != nil && curStmt.AffectedRows != nil {
					summary = fmt.Sprintf("执行成功，影响 %d 行。", *curStmt.AffectedRows)
				} else if curStmt != nil && curStmt.Message != "" {
					summary = curStmt.Message
				}
				ui.Box().Style(style.Width(style.Percent(100)), style.Padding(10, 12)).Children(func() {
					ui.Text(summary).Style(style.FontSize(12), style.TextColor(p.Muted))
				})
			}

			// Footer actions: Copy CSV / Copy JSON / Copy Markdown / Quote to Composer / Send to Session / Open in DBX
			ui.Row().
				Style(style.Width(style.Percent(100)), style.Padding(6, 10), style.Gap(6), style.Align(style.Center), style.Wrap(true), style.Background(p.CardActive), style.BorderColor(p.Border), style.BorderWidth(1, 0, 0, 0)).
				Children(func() {
					if res != nil && curStmt != nil && len(curStmt.Columns) > 0 {
						csvBtn := linkageChipBtn("sql-csv-"+run.ID, p, "copy", "复制 CSV", "复制当前结果集为 CSV", p.CardBg, p.Border, p.Ink)
						csvBtn.OnClick(func() {
							writeLinkageClipboard(rt, FormatSQLResultCSV(*res, safeIdx))
							v.store.PushToast("已复制 CSV 结果", state.ToastSuccess, 1800*time.Millisecond)
						})
					}
					if res != nil {
						jsonBtn := linkageChipBtn("sql-json-"+run.ID, p, "code", "复制 JSON", "复制结果为 JSON", p.CardBg, p.Border, p.Ink)
						jsonBtn.OnClick(func() {
							writeLinkageClipboard(rt, FormatSQLResultJSON(*res))
							v.store.PushToast("已复制 JSON 结果", state.ToastSuccess, 1800*time.Millisecond)
						})
					}
					mdBtn := linkageChipBtn("sql-md-"+run.ID, p, "copy", "复制 Markdown", "复制结果为 Markdown 表格", p.CardBg, p.Border, p.Muted)
					mdBtn.OnClick(func() {
						writeLinkageClipboard(rt, buildResultMarkdown())
						v.store.PushToast("已复制 Markdown 结果", state.ToastSuccess, 1800*time.Millisecond)
					})

					ui.Spacer()

					quoteBtn := linkageChipBtn("sql-quote-"+run.ID, p, "chat", "引用结果到输入框", "将 SQL 执行结果填入输入框以便继续对话", p.CardBg, p.Border, p.Ink)
					quoteBtn.OnClick(func() {
						v.appendQuoteToComposer(buildResultMarkdown())
					})
					if snap.HasSession {
						sendBtn := linkageChipBtn("sql-send-"+run.ID, p, "send", "发给当前会话", "直接将执行结果发送给当前会话 Agent", p.Blue, p.Blue, style.Hex("#FFFFFF"))
						sendBtn.OnClick(func() {
							v.sendTextDirectlyToSession(buildResultMarkdown())
						})
					}
					dbxBtn := linkageChipBtn("sql-res-dbx-"+run.ID, p, "database", "在 DBX 打开", "在右侧 DBX 工作台查看完整结果与表结构", p.CardBg, p.Border, p.Muted)
					dbxBtn.OnClick(func() {
						v.openSQLInDBX(run.SourceLabel, run.SQL)
					})
				})
		})
}

func (v *View) renderSQLTabularGrid(p theme.Palette, runID string, stmt api.DBXStatementResult) {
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

	ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Percent(100))).Key("sql-tbl-scroll-" + runID).
		Children(func() {
			ui.Column().Children(func() {
				// Header row
				ui.Row().
					Style(style.Background(p.WellBg), style.BorderColor(p.Border), style.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						for ci, col := range cols {
							tip := col.Name
							if col.DataType != "" {
								tip += " (" + col.DataType + ")"
							}
							ui.Box().Key(fmt.Sprintf("sql-th-%s-%d", runID, ci)).
								Style(style.Width(colWidths[ci]), style.Padding(5, 8), style.BorderColor(p.Border), style.NoShrink(true), style.BorderWidth(0, 1, 0, 0)).Tooltip(tip).
								Children(func() {
									ui.Text(col.Name).
										Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(700), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
								})
						}
					})

				if len(rows) == 0 {
					ui.Box().Style(style.Padding(10, 12)).Children(func() {
						ui.Text("（0 行结果）").Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(p.Subtle))
					})
					return
				}

				// Data rows
				for ri, row := range rows {
					rowBg := p.CardBg
					if ri%2 == 1 {
						rowBg = p.CardActive
					}
					ui.Row().Key(fmt.Sprintf("sql-tr-%s-%d", runID, ri)).
						Style(style.Background(rowBg), style.BorderColor(p.Border.Alpha(0.55)), style.BorderWidth(0, 0, 1, 0)).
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
								cell := ui.Box().Key(fmt.Sprintf("sql-td-%s-%d-%d", runID, ri, ci)).
									Style(
										style.Width(colWidths[ci]),
										style.Padding(4.5, 8),
										style.BorderColor(p.Border.Alpha(0.4)),
										style.Cursor(style.CursorPointer),
										style.NoShrink(true),
										style.BorderWidth(0, 1, 0, 0),
										style.Hover(style.Background(p.BlueSoft)),
									).Tooltip(disp + "\n（点击复制单元格）")
								cell.Children(func() {
									ui.Text(disp).
										Style(style.Font("monospace"), style.FontSize(11), style.TextColor(txtCol), style.SingleLine(true), style.Ellipsis("…"))
								})
								cell.OnClick(func() {
									rawVal := formatCellRaw(cellVal)
									if isNull {
										rawVal = "NULL"
									}
									writeLinkageClipboard(linkagesFor(v), rawVal)
									v.store.PushToast("已复制单元格内容", state.ToastSuccess, 1600*time.Millisecond)
								})
							}
						})
				}

				if truncatedRows || truncatedCols {
					note := fmt.Sprintf("仅预览前 %d / %d 行", len(rows), len(stmt.Rows))
					if truncatedCols {
						note += fmt.Sprintf(" · %d / %d 列", len(cols), len(stmt.Columns))
					}
					note += "（复制 CSV/JSON 或在 DBX 打开查看完整结果）"
					ui.Box().Style(style.Padding(5, 10)).Children(func() {
						ui.Text(note).Style(style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true))
					})
				}
			})
		})
}

func (v *View) renderBastionConfirmBanner(p theme.Palette, rt *linkageRuntime, conf *bastionConfirmState) {
	ui.Column().Key("bastion-conf-"+conf.BlockKey).
		Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Gap(6), style.Background(p.RedSoft), style.BorderColor(p.Red.Alpha(0.55)), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			ui.Row().Style(style.Align(style.Center), style.Gap(6), style.Wrap(true)).Children(func() {
				svgIcon("alert-triangle", 14, p.Red)
				ui.Text("高危 Shell 命令确认").Style(style.FontSize(12), style.FontWeight(700), style.TextColor(p.Red), style.SingleLine(true))
				hostDesc := conf.SessionTitle
				if conf.Host != "" {
					hostDesc = fmt.Sprintf("%s (%s@%s:%d)", conf.SessionTitle, conf.Username, conf.Host, conf.Port)
				}
				ui.Text(hostDesc).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Ink), style.SingleLine(true))
			})
			ui.Text("该命令包含删除、权限或服务变更操作，请确认无误后继续执行。").Style(style.FontSize(11.5), style.TextColor(p.Ink))
			ui.Row().Style(style.Gap(8)).Children(func() {
				cancelBtn := linkageChipBtn("bsh-conf-cancel-"+conf.BlockKey, p, "x", "取消", "取消执行", p.CardBg, p.Border, p.Ink)
				cancelBtn.OnClick(func() {
					rt.mu.Lock()
					delete(rt.bastionPendingConfirm, conf.BlockKey)
					rt.mu.Unlock()
					v.linkagesRev.Bump()
				})
				okBtn := linkageChipBtn("bsh-conf-go-"+conf.BlockKey, p, "play", "确认执行", "在远程 SSH 终端执行命令", p.Red, p.Red, style.Hex("#FFFFFF"))
				okBtn.OnClick(func() {
					v.triggerBastionShellRun(rt, conf.BlockKey, api.BastionSessionSummary{
						ID:       conf.SessionID,
						Title:    conf.SessionTitle,
						Host:     conf.Host,
						Port:     conf.Port,
						Username: conf.Username,
					}, conf.Command, true)
				})
			})
		})
}

func (v *View) renderBastionResultCard(p theme.Palette, rt *linkageRuntime, run *bastionRunState) {
	ui.Column().Key("bastion-res-"+run.BlockKey).
		Style(style.Width(style.Percent(100)), style.Background(p.CardBg), style.BorderColor(p.Border), style.BorderWidth(1, 0, 0, 0)).
		Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Padding(6, 10), style.Gap(6), style.Align(style.Center), style.Background(p.CardActive), style.BorderColor(p.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				switch {
				case run.Running:
					theme.LiveSpinner(p, 11)
					ui.Text("正在远程终端执行…").Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.Blue), style.SingleLine(true))
				case run.Err != "":
					svgIcon("x-circle", 12, p.Red)
					ui.Text("执行失败").Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.Red), style.SingleLine(true))
				case run.Result != nil && run.Result.TimedOut:
					svgIcon("alert-triangle", 12, p.Amber)
					ui.Text("已超时（部分输出）").Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.Amber), style.SingleLine(true))
				case run.Result != nil && run.Result.OK:
					svgIcon("check", 12, p.Emerald)
					ui.Textf("exit %d", run.Result.ExitCode).Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(650), style.TextColor(p.Emerald), style.SingleLine(true))
				default:
					svgIcon("x-circle", 12, p.Red)
					code := -1
					if run.Result != nil {
						code = run.Result.ExitCode
					}
					ui.Textf("exit %d", code).Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(650), style.TextColor(p.Red), style.SingleLine(true))
				}
				meta := run.SessionTitle
				if run.Result != nil && run.Result.DurationMS > 0 {
					meta += fmt.Sprintf(" · %d ms", run.Result.DurationMS)
				}
				ui.Text(meta).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Subtle), style.SingleLine(true))
				ui.Spacer()
				if !run.Running {
					sendBtn := linkageChipBtn("bsh-quote-"+run.BlockKey, p, "chat", "发给 Agent 继续排查", "将远程命令输出填入输入框", p.EmeraldSoft, p.Emerald.Alpha(0.45), p.Emerald)
					sendBtn.OnClick(func() {
						body := ""
						if run.Result != nil {
							body = fmt.Sprintf("我已在「%s」执行命令（exit=%d）：\n```bash\n%s\n```\n输出如下，请继续协助排查：\n```text\n%s\n```",
								run.SessionTitle, run.Result.ExitCode, run.Command, strings.TrimSpace(run.Result.Output))
						} else {
							body = fmt.Sprintf("在「%s」执行命令失败：%s", run.SessionTitle, run.Err)
						}
						v.appendQuoteToComposer(body)
					})
				}
				termBtn := linkageChipBtn("bsh-term-"+run.BlockKey, p, "terminal", "查看终端", "打开右侧 SSH 桥接面板", p.CardBg, p.Border, p.Muted)
				termBtn.OnClick(func() {
					v.openSidecar(sidecarTabBastion)
				})
				closeBtn := linkageChipBtn("bsh-close-"+run.BlockKey, p, "x", "", "关闭输出", p.CardBg, p.Border, p.Muted)
				closeBtn.OnClick(func() {
					rt.mu.Lock()
					delete(rt.bastionRuns, run.BlockKey)
					rt.mu.Unlock()
					v.linkagesRev.Bump()
				})
			})

			outText := run.Err
			if outText == "" && run.Result != nil {
				outText = run.Result.Output
			}
			if !run.Running && strings.TrimSpace(outText) != "" {
				ui.Box().Style(style.Width(style.Percent(100)), style.Padding(8, 12), style.Background(p.CodeBg)).Children(func() {
					ui.Text(truncateRunesEllipsis(strings.TrimSpace(outText), 1600)).
						Style(style.Font("monospace"), style.FontSize(11.5), style.LineHeight(1.45), style.TextColor(p.Ink)).
						Selectable()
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

func (v *View) renderMermaidCodeCard(
	rt *linkageRuntime,
	mountKey string,
	b *markdown.CodeBlockView,
	showSourceSig *ui.Signal[bool],
	computeKeys func(string) (string, string, string),
) {
	ui.Column().Key("mermaid-card-"+mountKey).
		Style(
			style.Width(style.Percent(100)),
			style.Radius(10),
			style.Background(func() style.Color { return theme.For(v.store.DarkSig().Get()).CardBg }),
			style.BorderWidth(1),
			style.BorderColor(func() style.Color { return theme.For(v.store.DarkSig().Get()).Border }),
			style.Overflow(style.Clip),
		).
		Children(func() {
			ui.Row().
				Style(
					style.Width(style.Percent(100)),
					style.Padding(6, 10),
					style.Gap(6),
					style.Align(style.Center),
					style.Background(func() style.Color { return theme.For(v.store.DarkSig().Get()).CardActive }),
					style.BorderColor(func() style.Color { return theme.For(v.store.DarkSig().Get()).Border }),
					style.BorderWidth(0, 0, 1, 0),
				).
				Children(func() {
					ui.Dynamic(func() {
						p := theme.For(v.store.DarkSig().Get())
						sum := ParseMermaidSummary(b.Code())
						svgIcon("prism", 13, p.Violet)
						ui.Text("Mermaid 图表").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
						ui.Box().Style(style.Padding(1, 6), style.Radius(4), style.Background(p.VioletSoft), style.NoShrink(true)).Children(func() {
							ui.Text(sum.DiagramKind).Style(style.Font("monospace"), style.FontSize(9.5), style.FontWeight(700), style.TextColor(p.Violet), style.SingleLine(true))
						})
						if sum.EdgeCount > 0 {
							ui.Textf("%d 条关系 · %d 行", sum.EdgeCount, sum.LineCount).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true))
						}
					})

					ui.Spacer()

					ui.Dynamic(func() {
						p := theme.For(v.store.DarkSig().Get())
						showSource := showSourceSig.Get()
						srcLbl := "查看源码"
						if showSource {
							srcLbl = "结构概览"
						}
						srcBtn := linkageChipBtn("mmd-src-"+mountKey, p, "code", srcLbl, "切换 Mermaid 结构概览与源码", p.CardBg, p.Border, p.Muted)
						srcBtn.OnClick(func() {
							next := !showSourceSig.Peek()
							showSourceSig.Set(next)
							_, stableKey, _ := computeKeys(ui.Untrack(b.Code))
							rt.mu.Lock()
							rt.mermaidShowSource[stableKey] = next
							rt.mu.Unlock()
						})
						prevBtn := linkageChipBtn("mmd-sidecar-"+mountKey, p, "eye", "侧栏预览", "在右侧工作台展开预览 Mermaid 图表", p.VioletSoft, p.Violet.Alpha(0.4), p.Violet)
						prevBtn.OnClick(func() {
							v.openInlineArtifactInSidecar("mermaid", "Mermaid 架构图.mmd", ui.Untrack(b.Code))
						})
					})

					b.CopyButton()
				})

			ui.Show(showSourceSig, func() {
				ui.Column().Style(
					style.Width(style.Percent(100)),
					style.Padding(4, 6),
					style.Background(func() style.Color { return theme.For(v.store.DarkSig().Get()).CodeBg }),
				).Children(func() {
					b.Body()
				})
			}, func() {
				ui.Dynamic(func() {
					p := theme.For(v.store.DarkSig().Get())
					sum := ParseMermaidSummary(b.Code())
					ui.Column().Style(style.Width(style.Percent(100)), style.Padding(10, 14), style.Gap(4), style.Background(p.CodeBg)).Children(func() {
						for idx, line := range sum.Preview {
							ui.Text(line).Key(fmt.Sprintf("mmd-ln-%s-%d", mountKey, idx)).
								Style(style.Font("monospace"), style.FontSize(11.5), style.LineHeight(1.45), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
						}
						if sum.LineCount > len(sum.Preview)+1 {
							ui.Textf("… 其余 %d 行，点击「侧栏预览」或「查看源码」展开", sum.LineCount-len(sum.Preview)-1).
								Style(style.FontSize(11), style.TextColor(p.Subtle))
						}
					})
				})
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

	out.SQLRunbookSteps = ExtractSQLRunbookSteps(text, workspace)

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
func (v *View) renderMessageLinkages(p theme.Palette, snapPtr *viewSnapshot, msg api.Message, parsed parsedMessageBody) {
	if snapPtr == nil {
		return
	}
	snap := *snapPtr
	rt := linkagesFor(v)
	ext := v.cachedMessageLinkages(rt, msg.ID, parsed.CleanText, snap.Session.Workspace)

	// 1. Codex HTML Visualization cards
	if len(parsed.Visualizations) > 0 {
		ui.Column().Key("vis-list-"+msg.ID).Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
			for idx, visPath := range parsed.Visualizations {
				visPath := visPath
				name := baseNameOfPath(visPath)
				card := ui.Row().Key(fmt.Sprintf("vis-%s-%d", msg.ID, idx)).
					Style(style.Width(style.Percent(100)), style.Padding(8, 12), style.Gap(8), style.Align(style.Center), style.Radius(9), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border))
				card.Children(func() {
					svgIcon("globe", 15, p.Blue)
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
						ui.Text("交互可视化预览 · "+name).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
						ui.Text(visPath).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true), style.Ellipsis("…"))
					})
					openBtn := linkageChipBtn(fmt.Sprintf("vis-open-%s-%d", msg.ID, idx), p, "eye", "侧栏预览", "在右侧预览交互 HTML 页面", p.BlueSoft, p.Blue.Alpha(0.45), p.Blue)
					openBtn.OnClick(func() {
						v.openSidecarForPath(visPath)
					})
				})
			}
		})
	}

	// 2. Linked .sql workspace file(s) & multi-step SQL Runbook card (1:1 SqlRunbookCard.tsx)
	showRunbook := len(ext.SQLRunbookSteps) >= 2 || (len(ext.SQLRunbookSteps) == 1 && ext.SQLRunbookSteps[0].Kind == "file")
	if showRunbook && v.store.IsPluginEnabled("dbx-viewer") {
		v.ensureDBXHydrated(rt, false)
		v.renderSQLRunbookCard(p, rt, snap, msg.ID, ext.SQLRunbookSteps)
	}

	// 3. Entity & Plugin Linkage Chips (GitLab CI / Noosphere / Meetings / Todo)
	if len(ext.EntityChips) > 0 {
		ui.Row().Key("entity-chips-"+msg.ID).Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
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
				chip := linkageChipBtn(fmt.Sprintf("ent-chip-%s-%d", msg.ID, idx), p, icon, ch.Label, tip, bg, bd, ink)
				chip.OnClick(func() {
					if ch.SidecarTo != "" {
						v.openSidecar(ch.SidecarTo)
					} else if ch.Route == state.RouteNoosphere {
						v.navigateToNoosphere(ch.RealmID, ch.SubTab)
					} else if ch.Route != "" {
						v.store.Navigate(ch.Route, ch.SubTab)
						v.invalidate()
					}
				})
			}
		})
	}

	// 4. Optional Quick Capture to Noosphere inline bar (when toggled open for this message)
	rt.mu.RLock()
	captureOpen := rt.captureMsgID == msg.ID
	rt.mu.RUnlock()
	if captureOpen {
		v.renderQuickNoosphereCaptureBar(p, rt, msg.ID, parsed.CleanText)
	}
}

// renderFooterLinkageActions renders optional linkage icons in the assistant footer toolbar
// (e.g., Quick Capture to Noosphere). Safe to call as a 1-line hook in chat/stream.go.
func (v *View) renderFooterLinkageActions(p theme.Palette, msgID, body string) {
	if strings.TrimSpace(body) == "" {
		return
	}
	rt := linkagesFor(v)
	rt.mu.RLock()
	active := rt.captureMsgID == msgID
	rt.mu.RUnlock()

	attrs := []style.Attr{
		style.Width(24),
		style.Height(24),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Radius(6),
		style.Cursor(style.CursorPointer),
		style.NoShrink(true),
	}
	icCol := p.Subtle
	if active {
		attrs = append(attrs, style.Background(p.VioletSoft))
		icCol = p.Violet
	} else {
		attrs = append(attrs, style.Hover(style.Background(p.CardHover)))
	}
	btn := ui.Box().Key("noo-cap-btn-" + msgID).
		Style(attrs...).Tooltip("记入识海记忆").
		Label("记入识海")
	btn.Children(func() {
		svgIcon("noosphere", 13, icCol)
	})
	btn.OnClick(func() {
		v.toggleNoosphereCapture(msgID, body)
	})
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

// toggleNoosphereCapture opens or closes the inline Quick Capture to Noosphere form for msgID,
// hydrating available realms dynamically rather than hardcoding realm/kind (CHAT-P1-22).
func (v *View) toggleNoosphereCapture(msgID, text string) {
	rt := linkagesFor(v)
	snap := v.snapshotPtr()
	realms := snap.NoosphereRealms
	activeRealm := strings.TrimSpace(snap.NoosphereActiveRealmID)

	var nextTitle string
	var syncTitle bool
	var needFetchRealms bool
	rt.mu.Lock()
	if rt.captureMsgID == msgID {
		rt.captureMsgID = ""
	} else {
		rt.captureMsgID = msgID
		if rt.captureKind == "" {
			rt.captureKind = "insight"
		}
		if len(realms) > 0 {
			rt.captureRealms = append([]api.NoosphereRealm(nil), realms...)
		}
		if len(rt.captureRealms) == 0 && !rt.captureRealmsFetching && v.client != nil {
			rt.captureRealmsFetching = true
			needFetchRealms = true
		}
		if activeRealm != "" {
			rt.captureRealmID = activeRealm
		} else if len(rt.captureRealms) > 0 {
			rt.captureRealmID = rt.captureRealms[0].ID
		} else if rt.captureRealmID == "" {
			rt.captureRealmID = "realm_work"
		}
		first := strings.TrimSpace(text)
		if idx := strings.IndexByte(first, '\n'); idx > 0 {
			first = first[:idx]
		}
		first = strings.TrimLeft(first, "#>-*• ")
		if first == "" {
			first = "对话摘录"
		}
		nextTitle = truncateRunesEllipsis(first, 48)
		rt.captureTitle = nextTitle
		syncTitle = true
	}
	rt.mu.Unlock()
	if syncTitle {
		if rt.captureTitleSig == nil {
			rt.captureTitleSig = ui.NewSignal(nextTitle).OwnedWrite()
		} else {
			rt.captureTitleSig.Set(nextTitle)
		}
	}
	if needFetchRealms {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			fetched, err := v.client.ListNoosphereRealms(ctx)
			rt.mu.Lock()
			rt.captureRealmsFetching = false
			if err == nil && len(fetched) > 0 {
				rt.captureRealms = fetched
				found := false
				for _, r := range fetched {
					if r.ID == rt.captureRealmID {
						found = true
						break
					}
				}
				if !found {
					rt.captureRealmID = fetched[0].ID
				}
			}
			rt.mu.Unlock()
			v.linkagesRev.Notify()
		}()
	}
	v.linkagesRev.Bump()
}

func quickCaptureRealmOptions(storeRealms, cachedRealms []api.NoosphereRealm) []api.NoosphereRealm {
	if len(storeRealms) > 0 {
		return storeRealms
	}
	if len(cachedRealms) > 0 {
		return cachedRealms
	}
	return []api.NoosphereRealm{
		{ID: "realm_work", Name: "工作"},
		{ID: "realm_personal", Name: "个人"},
		{ID: "realm_learning", Name: "研学"},
	}
}

func (v *View) renderQuickNoosphereCaptureBar(p theme.Palette, rt *linkageRuntime, msgID, body string) {
	snap := v.snapshotPtr()
	rt.mu.RLock()
	title := rt.captureTitle
	kind := rt.captureKind
	realmID := rt.captureRealmID
	saving := rt.captureSaving
	cachedRealms := append([]api.NoosphereRealm(nil), rt.captureRealms...)
	rt.mu.RUnlock()

	if kind == "" {
		kind = "insight"
	}
	realms := quickCaptureRealmOptions(snap.NoosphereRealms, cachedRealms)
	if realmID == "" && len(realms) > 0 {
		realmID = realms[0].ID
	}

	if rt.captureTitleSig == nil {
		rt.captureTitleSig = ui.NewSignal(title).OwnedWrite()
	}

	kinds := []struct{ id, label string }{
		{"insight", "洞察"},
		{"decision", "决策"},
		{"reference", "参考"},
		{"fact", "事实"},
	}

	ui.Column().Key("noo-cap-"+msgID).
		Style(style.Width(style.Percent(100)), style.Padding(8, 10), style.Gap(7), style.Radius(9), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Violet.Alpha(0.45))).
		Children(func() {
			// Row 1: Title input + Save / Cancel
			ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
				svgIcon("noosphere", 13.5, p.Violet)
				ui.Text("记入识海").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Violet), style.SingleLine(true), style.NoShrink(true))
				ui.TextInputBase(rt.captureTitleSig).
					Placeholder("输入简短标题…").
					OnChange(func() {
						rt.mu.Lock()
						rt.captureTitle = rt.captureTitleSig.Peek()
						rt.mu.Unlock()
					}).
					Key("noo-cap-title-"+msgID).
					Style(style.Grow(1), style.MinWidth(120), style.FontSize(12), style.TextColor(p.Ink), style.PlaceholderColor(p.Subtle))

				saveLbl := "保存"
				if saving {
					saveLbl = "保存中…"
				}
				saveBtn := linkageChipBtn("noo-cap-save-"+msgID, p, "check", saveLbl, "保存到识海记忆", p.Violet, p.Violet, style.Hex("#FFFFFF"))
				saveBtn.OnClick(func() {
					rt.mu.Lock()
					if rt.captureSaving {
						rt.mu.Unlock()
						return
					}
					if v.client == nil {
						rt.mu.Unlock()
						v.store.PushToast("离线模式下无法写入识海", state.ToastWarning, 2500*time.Millisecond)
						return
					}
					ttl := strings.TrimSpace(rt.captureTitleSig.Peek())
					if ttl == "" {
						ttl = strings.TrimSpace(rt.captureTitle)
					}
					kd := rt.captureKind
					if kd == "" {
						kd = kind
					}
					rm := rt.captureRealmID
					if rm == "" {
						rm = realmID
					}
					rt.captureSaving = true
					rt.mu.Unlock()
					v.linkagesRev.Bump()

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
					}(ttl, kd, rm, strings.TrimSpace(body))
				})
				cancelBtn := linkageChipBtn("noo-cap-cancel-"+msgID, p, "x", "取消", "取消", p.CardBg, p.Border, p.Muted)
				cancelBtn.OnClick(func() {
					rt.mu.Lock()
					rt.captureMsgID = ""
					rt.mu.Unlock()
					v.linkagesRev.Bump()
				})
			})

			// Row 2: Selectable Target Realm & Entry Kind chips (CHAT-P1-22)
			ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Text("目标领域").Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(p.Subtle), style.SingleLine(true))
				for _, r := range realms {
					r := r
					rName := strings.TrimSpace(r.Name)
					if rName == "" {
						rName = r.ID
					}
					selected := r.ID == realmID
					bg, bd, fg := p.CardBg, p.Border, p.Muted
					if selected {
						bg, bd, fg = p.VioletSoft, p.Violet, p.Violet
					}
					chip := ui.Row().Key("noo-cap-realm-"+msgID+"-"+r.ID).
						Style(style.Height(22), style.Padding(0, 7), style.Align(style.Center), style.Radius(6), style.Background(bg), style.BorderWidth(1), style.BorderColor(bd), style.Cursor(style.CursorPointer)).
						Label("选择领域 " + rName)
					chip.Children(func() {
						ui.Text(rName).Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
					})
					chip.OnClick(func() {
						rt.mu.Lock()
						rt.captureRealmID = r.ID
						rt.mu.Unlock()
						v.linkagesRev.Bump()
					})
				}

				ui.Box().Style(style.Width(1), style.Height(14), style.Background(p.Border))

				ui.Text("类型").Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(p.Subtle), style.SingleLine(true))
				for _, kd := range kinds {
					kd := kd
					selected := kd.id == kind
					bg, bd, fg := p.CardBg, p.Border, p.Muted
					if selected {
						bg, bd, fg = p.OrangeSoft, p.Orange, p.Orange
					}
					chip := ui.Row().Key("noo-cap-kind-"+msgID+"-"+kd.id).
						Style(style.Height(22), style.Padding(0, 7), style.Align(style.Center), style.Radius(6), style.Background(bg), style.BorderWidth(1), style.BorderColor(bd), style.Cursor(style.CursorPointer)).
						Label("选择类型 " + kd.label)
					chip.Children(func() {
						ui.Text(kd.label).Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
					})
					chip.OnClick(func() {
						rt.mu.Lock()
						rt.captureKind = kd.id
						rt.mu.Unlock()
						v.linkagesRev.Bump()
					})
				}
			})
		})
}
