package chat

import (
	"encoding/json"
	"fmt"
	"math"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// --- Tool classification & parameter deduplication (ToolOutputBlock.tsx 1:1) ---

var (
	richReadToolNames = map[string]bool{
		"read_file":         true,
		"fileread":          true,
		"view_file":         true,
		"view_file_outline": true,
		"view_code_item":    true,
		"read_resource":     true,
		"read":              true,
	}
	richImageToolNames = map[string]bool{
		"imageview":      true,
		"image_view":     true,
		"vision_analyze": true,
	}
	richSearchToolNames = map[string]bool{
		"search_files":  true,
		"filesearch":    true,
		"grep":          true,
		"grep_search":   true,
		"find_by_name":  true,
		"search_web":    true,
		"web_search":    true,
		"searchcontext": true,
	}
	// ALIAS_CANONICAL 1:1 with frontend/src/features/chat/ToolOutputBlock.tsx:63-96
	toolAliasCanonical = map[string]string{
		"path":               "path",
		"absolutepath":       "path",
		"targetfile":         "path",
		"file":               "path",
		"directorypath":      "directory",
		"searchpath":         "directory",
		"searchdirectory":    "directory",
		"directory":          "directory",
		"startline":          "start_line",
		"start_line":         "start_line",
		"endline":            "end_line",
		"end_line":           "end_line",
		"byteoffset":         "byte_offset",
		"byte_offset":        "byte_offset",
		"commandline":        "command",
		"command":            "command",
		"cmd":                "command",
		"cwd":                "cwd",
		"toolsummary":        "summary",
		"summary":            "summary",
		"query":              "query",
		"pattern":            "query",
		"target":             "old_string",
		"targetcontent":      "old_string",
		"old_string":         "old_string",
		"replacement":        "new_string",
		"replacementcontent": "new_string",
		"new_string":         "new_string",
		"waitmsbeforeasync":  "_ignore_wait",
		"bypasssandbox":      "bypass_sandbox",
		"isdaemon":           "is_daemon",
		"overwrite":          "overwrite",
	}
	// FRIENDLY_LABELS 1:1 with frontend/src/features/chat/ToolOutputBlock.tsx:98-141
	toolFriendlyLabels = map[string]string{
		"path":            "路径",
		"directory":       "目录",
		"start_line":      "起始行",
		"end_line":        "结束行",
		"byte_offset":     "字节偏移",
		"query":           "查询",
		"command":         "命令",
		"cwd":             "工作目录",
		"summary":         "摘要",
		"action":          "操作",
		"Action":          "操作",
		"name":            "名称",
		"Name":            "名称",
		"role":            "角色",
		"Role":            "角色",
		"TypeName":        "类型",
		"Model":           "模型",
		"model":           "模型",
		"Workspace":       "工作区",
		"workspace":       "工作区",
		"brief":           "任务简报",
		"title":           "标题",
		"Prompt":          "提示词",
		"prompt":          "提示词",
		"Recipient":       "接收方",
		"Message":         "消息",
		"text":            "内容",
		"since":           "起始序号",
		"mentions_only":   "仅响应提及",
		"TaskId":          "任务 ID",
		"DurationSeconds": "定时(秒)",
		"CronExpression":  "Cron",
		"Description":     "描述",
		"ScriptPath":      "脚本",
		"Url":             "链接",
		"url":             "链接",
		"Uri":             "资源",
		"uri":             "资源",
		"domain":          "域名",
		"bypass_sandbox":  "跳过沙箱",
		"is_daemon":       "常驻进程",
		"overwrite":       "覆盖写入",
	}
	toolParamDisplayOrder = map[string]int{
		"path":            10,
		"directory":       12,
		"query":           14,
		"start_line":      16,
		"end_line":        18,
		"byte_offset":     20,
		"command":         22,
		"cwd":             24,
		"summary":         26,
		"Role":            28,
		"role":            28,
		"Name":            30,
		"name":            30,
		"TypeName":        32,
		"Model":           34,
		"model":           34,
		"Workspace":       36,
		"workspace":       36,
		"Action":          38,
		"action":          38,
		"title":           40,
		"Description":     42,
		"brief":           44,
		"Prompt":          46,
		"prompt":          46,
		"Recipient":       48,
		"Message":         50,
		"text":            52,
		"ScriptPath":      54,
		"Url":             56,
		"url":             56,
		"Uri":             58,
		"uri":             58,
		"domain":          60,
		"TaskId":          62,
		"DurationSeconds": 64,
		"CronExpression":  66,
		"since":           68,
		"mentions_only":   70,
		"bypass_sandbox":  72,
		"is_daemon":       74,
		"overwrite":       76,
		"old_string":      80,
		"new_string":      82,
	}
)

type toolParamEntry struct {
	Key   string
	Label string
	Value any
}

func isRichReadTool(toolName string) bool {
	return richReadToolNames[strings.ToLower(strings.TrimSpace(toolName))]
}

func isRichImageTool(toolName string) bool {
	return richImageToolNames[strings.ToLower(strings.TrimSpace(toolName))]
}

func isRichSearchTool(toolName string) bool {
	return richSearchToolNames[strings.ToLower(strings.TrimSpace(toolName))]
}

func isRichWebSearchTool(toolName string) bool {
	l := strings.ToLower(strings.TrimSpace(toolName))
	return l == "search_web" || l == "web_search"
}

func isRichListDirTool(toolName string) bool {
	return strings.EqualFold(strings.TrimSpace(toolName), "list_dir")
}

func isImagePathOrDataURI(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	if strings.HasPrefix(strings.ToLower(s), "data:image/") {
		return true
	}
	return isImageFilename(s) || isInlineImagePath(s)
}

// dedupeToolPayload deduplicates case/alias duplicates emitted by Antigravity normalization
// (e.g. Path + path, StartLine + start_line) and maps keys to Chinese friendly labels.
func dedupeToolPayload(payload map[string]any) []toolParamEntry {
	if len(payload) == 0 {
		return nil
	}
	rawKeys := make([]string, 0, len(payload))
	for k := range payload {
		rawKeys = append(rawKeys, k)
	}
	sort.Strings(rawKeys)

	seen := make(map[string]bool, len(rawKeys))
	entries := make([]toolParamEntry, 0, len(rawKeys))
	for _, rawKey := range rawKeys {
		val := payload[rawKey]
		if val == nil {
			continue
		}
		if s, ok := val.(string); ok && s == "" {
			continue
		}
		lower := strings.ToLower(rawKey)
		canonical, ok := toolAliasCanonical[lower]
		if !ok {
			canonical = rawKey
		}
		if canonical == "_ignore_wait" || seen[canonical] {
			continue
		}
		seen[canonical] = true
		label := toolFriendlyLabels[canonical]
		if label == "" {
			label = toolFriendlyLabels[rawKey]
		}
		if label == "" {
			label = rawKey
		}
		entries = append(entries, toolParamEntry{
			Key:   canonical,
			Label: label,
			Value: val,
		})
	}
	sort.SliceStable(entries, func(i, j int) bool {
		oi, oki := toolParamDisplayOrder[entries[i].Key]
		if !oki {
			oi = 100
		}
		oj, okj := toolParamDisplayOrder[entries[j].Key]
		if !okj {
			oj = 100
		}
		if oi != oj {
			return oi < oj
		}
		return entries[i].Key < entries[j].Key
	})
	return entries
}

func formatToolParamValue(val any) string {
	switch v := val.(type) {
	case string:
		return v
	case bool:
		return strconv.FormatBool(v)
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case int32:
		return strconv.FormatInt(int64(v), 10)
	case float64:
		if !math.IsNaN(v) && !math.IsInf(v, 0) && math.Trunc(v) == v && math.Abs(v) < 1e15 {
			return strconv.FormatInt(int64(v), 10)
		}
		return strconv.FormatFloat(v, 'f', -1, 64)
	case float32:
		f := float64(v)
		if !math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f && math.Abs(f) < 1e7 {
			return strconv.FormatInt(int64(f), 10)
		}
		return strconv.FormatFloat(f, 'f', -1, 32)
	case json.Number:
		return v.String()
	default:
		if b, err := json.MarshalIndent(v, "", "  "); err == nil {
			return string(b)
		}
		return fmt.Sprint(v)
	}
}

func shortenDisplayPath(fullPath, workspace string) (name, dir string) {
	trimmed := strings.TrimSpace(fullPath)
	if trimmed == "" {
		return "", ""
	}
	norm := strings.ReplaceAll(trimmed, `\`, "/")
	if norm != "/" {
		norm = strings.TrimRight(norm, "/")
	}
	idx := strings.LastIndexByte(norm, '/')
	if idx < 0 {
		return norm, ""
	}
	name = norm[idx+1:]
	if name == "" {
		name = norm
	}
	dir = norm[:idx]
	if ws := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(workspace), `\`, "/"), "/"); ws != "" {
		dirCmp := dir
		wsCmp := ws
		if len(ws) >= 2 && ws[1] == ':' {
			dirCmp = strings.ToLower(dir)
			wsCmp = strings.ToLower(ws)
		}
		if dirCmp == wsCmp {
			dir = ""
		} else if strings.HasPrefix(dirCmp, wsCmp+"/") {
			dir = dir[len(ws)+1:]
		}
	}
	if len(dir) > 52 {
		parts := strings.Split(strings.Trim(dir, "/"), "/")
		if len(parts) > 3 {
			dir = "…/" + strings.Join(parts[len(parts)-3:], "/")
		}
	}
	return name, dir
}

func shortenDirPath(dirPath, workspace string) string {
	trimmed := strings.TrimSpace(dirPath)
	if trimmed == "" {
		return ""
	}
	norm := strings.ReplaceAll(trimmed, `\`, "/")
	if norm != "/" {
		norm = strings.TrimRight(norm, "/")
	}
	if ws := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(workspace), `\`, "/"), "/"); ws != "" {
		nCmp := norm
		wCmp := ws
		if len(ws) >= 2 && ws[1] == ':' {
			nCmp = strings.ToLower(norm)
			wCmp = strings.ToLower(ws)
		}
		if nCmp == wCmp {
			return "."
		}
		if strings.HasPrefix(nCmp, wCmp+"/") {
			norm = norm[len(ws)+1:]
		}
	}
	if len(norm) > 56 {
		parts := strings.Split(strings.Trim(norm, "/"), "/")
		if len(parts) > 3 {
			norm = "…/" + strings.Join(parts[len(parts)-3:], "/")
		}
	}
	return norm
}

func parseJSONMap(text string) map[string]any {
	tr := strings.TrimSpace(text)
	if len(tr) < 2 || tr[0] != '{' || tr[len(tr)-1] != '}' {
		return nil
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(tr), &obj); err != nil || obj == nil {
		return nil
	}
	return obj
}

func firstStrFromMap(m map[string]any, keys ...string) string {
	if m == nil {
		return ""
	}
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func isSearchJSON(parsed map[string]any) bool {
	if parsed == nil {
		return false
	}
	if s, ok := parsed["matches_text"].(string); ok && strings.TrimSpace(s) != "" {
		return true
	}
	if _, ok := parsed["files"].([]any); ok {
		return true
	}
	if _, ok := parsed["matches"].([]any); ok {
		return true
	}
	return false
}

func hasReadFileJSONContent(parsed map[string]any) (string, bool) {
	if parsed == nil {
		return "", false
	}
	s, ok := parsed["content"].(string)
	return s, ok
}

// --- Structured Search Parsing (#2) ---

type searchMatchRow struct {
	Path    string
	Line    int
	Content string
}

type parsedSearchResult struct {
	Query       string
	SearchDir   string
	TotalCount  int
	HasCount    bool
	Truncated   bool
	Hint        string
	Rows        []searchMatchRow
	FallbackRaw string
	CopyText    string
}

var (
	groupedMatchLineRe = regexp.MustCompile(`^\s*(\d+)\s*[:|]\s*(.*)$`)
	knownPathBaseNames = map[string]bool{
		"makefile":    true,
		"dockerfile":  true,
		"jenkinsfile": true,
		"license":     true,
		"readme":      true,
		"go.mod":      true,
		"go.sum":      true,
	}
)

func looksLikeFilePathToken(s string) bool {
	p := strings.TrimSpace(s)
	if p == "" || len(p) > 360 {
		return false
	}
	if strings.Contains(p, "://") || strings.ContainsAny(p, "\t\r\n") {
		return false
	}
	if strings.HasPrefix(p, "{") || strings.HasPrefix(p, "[") || strings.HasPrefix(p, `"`) || strings.HasPrefix(p, "//") {
		return false
	}
	// Reject natural sentences (multiple spaces without an obvious path root).
	if strings.Contains(p, "  ") {
		return false
	}
	hasSep := strings.ContainsAny(p, `/\`)
	if strings.Contains(p, " ") && !hasSep {
		return false
	}
	if hasSep {
		// Reject prose like "A / B"
		if strings.Contains(p, " / ") || strings.Contains(p, ` \ `) {
			return false
		}
		return true
	}
	lower := strings.ToLower(p)
	if knownPathBaseNames[lower] {
		return true
	}
	dot := strings.LastIndexByte(p, '.')
	if dot > 0 && dot < len(p)-1 {
		ext := p[dot+1:]
		if len(ext) >= 1 && len(ext) <= 8 {
			for i := 0; i < len(ext); i++ {
				ch := ext[i]
				if !isASCIIAlpha(ch) && (ch < '0' || ch > '9') {
					return false
				}
			}
			return true
		}
	}
	return false
}

// parseFileLineContent parses grep/ripgrep style "path:line:content", "path:line:col:content",
// or "path:line" lines while preserving Windows drive prefixes (C:\repo\a.go:42:foo).
func parseFileLineContent(line string) (filePath string, lineNum int, content string, ok bool) {
	s := strings.TrimRight(line, "\r")
	if strings.TrimSpace(s) == "" || strings.Contains(s, "://") {
		return "", 0, "", false
	}
	startIdx := 0
	if len(s) >= 2 && isASCIIAlpha(s[0]) && s[1] == ':' {
		startIdx = 2
	}
	colon := strings.IndexByte(s[startIdx:], ':')
	if colon < 0 {
		return "", 0, "", false
	}
	colon += startIdx
	candPath := strings.TrimSpace(s[:colon])
	if !looksLikeFilePathToken(candPath) {
		return "", 0, "", false
	}
	rest := s[colon+1:]
	if rest == "" {
		return "", 0, "", false
	}
	d := 0
	for d < len(rest) && rest[d] >= '0' && rest[d] <= '9' && d < 8 {
		d++
	}
	if d == 0 {
		return "", 0, "", false
	}
	n, err := strconv.Atoi(rest[:d])
	if err != nil || n <= 0 {
		return "", 0, "", false
	}
	after := rest[d:]
	if after == "" {
		return candPath, n, "", true
	}
	if after[0] == ':' {
		after = after[1:]
		// Optional column number "42:10:content"
		cd := 0
		for cd < len(after) && after[cd] >= '0' && after[cd] <= '9' && cd < 6 {
			cd++
		}
		if cd > 0 && cd < len(after) && after[cd] == ':' {
			after = after[cd+1:]
		}
		return candPath, n, strings.TrimSpace(after), true
	}
	return "", 0, "", false
}

func parsePlainTextSearchMatches(raw string) []searchMatchRow {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	var rows []searchMatchRow
	var groupFile string
	groupHasMatch := false

	flushGroup := func() {
		if groupFile != "" && !groupHasMatch {
			rows = append(rows, searchMatchRow{Path: groupFile})
		}
		groupFile = ""
		groupHasMatch = false
	}

	nonEmpty := 0
	matchedLines := 0
	for _, rawLine := range lines {
		line := strings.TrimRight(rawLine, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed == "--" {
			continue
		}
		nonEmpty++

		// 1. Direct "file:line:content" / "file:line"
		if fp, ln, ct, ok := parseFileLineContent(line); ok {
			flushGroup()
			rows = append(rows, searchMatchRow{Path: fp, Line: ln, Content: ct})
			matchedLines++
			continue
		}

		// 2. Indented "101: content" or "101| content" under a grouped file path
		if groupFile != "" {
			if m := groupedMatchLineRe.FindStringSubmatch(line); len(m) == 3 {
				if ln, err := strconv.Atoi(m[1]); err == nil && ln > 0 {
					rows = append(rows, searchMatchRow{
						Path:    groupFile,
						Line:    ln,
						Content: strings.TrimSpace(m[2]),
					})
					groupHasMatch = true
					matchedLines++
					continue
				}
			}
		}

		// 3. Standalone file path header (or find_by_name file path line)
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			cand := trimmed
			// Strip trailing " (123 bytes)" from find_by_name if present
			if idx := strings.LastIndex(cand, " ("); idx > 0 && strings.HasSuffix(cand, ")") {
				maybePath := strings.TrimSpace(cand[:idx])
				if looksLikeFilePathToken(maybePath) {
					cand = maybePath
				}
			}
			if looksLikeFilePathToken(cand) {
				flushGroup()
				groupFile = cand
				groupHasMatch = false
				matchedLines++
				continue
			}
		}
	}
	flushGroup()

	if len(rows) == 0 || (nonEmpty >= 4 && matchedLines*2 < nonEmpty) {
		return nil
	}
	return rows
}

func parseSearchResults(toolName, rawText string, parsed map[string]any, payload map[string]any) parsedSearchResult {
	res := parsedSearchResult{
		Query:     firstStrFromMap(payload, "query", "pattern", "Query", "Pattern", "PatternQuery", "SearchQuery"),
		SearchDir: firstStrFromMap(payload, "DirectoryPath", "SearchPath", "SearchDirectory", "Directory", "directory", "path", "Path"),
		CopyText:  rawText,
	}

	if parsed != nil {
		if cnt, ok := firstIntFromMap(parsed, "total_count", "count"); ok {
			res.TotalCount = cnt
			res.HasCount = true
		}
		if tr, ok := parsed["truncated"].(bool); ok {
			res.Truncated = tr
		}
		res.Hint = firstStrFromMap(parsed, "hint", "_hint")

		// 1. Structured matches: [{path, line, content}]
		if rawMatches, ok := parsed["matches"].([]any); ok && len(rawMatches) > 0 {
			var copyLines []string
			for _, item := range rawMatches {
				m, ok := item.(map[string]any)
				if !ok {
					continue
				}
				p := firstStrFromMap(m, "path", "file", "Path", "File")
				if p == "" {
					continue
				}
				ln, _ := firstIntFromMap(m, "line", "line_number", "Line", "LineNumber")
				ct := firstStrFromMap(m, "content", "text", "snippet", "match", "Content")
				res.Rows = append(res.Rows, searchMatchRow{
					Path:    p,
					Line:    ln,
					Content: ct,
				})
				if ln > 0 {
					copyLines = append(copyLines, fmt.Sprintf("%s:%d:%s", p, ln, ct))
				} else {
					copyLines = append(copyLines, p)
				}
			}
			if len(copyLines) > 0 {
				res.CopyText = strings.Join(copyLines, "\n")
			}
		}

		// 2. matches_text string (path-grouped or file:line:content)
		matchesText, _ := parsed["matches_text"].(string)
		if len(res.Rows) == 0 && strings.TrimSpace(matchesText) != "" {
			res.CopyText = matchesText
			if rows := parsePlainTextSearchMatches(matchesText); len(rows) > 0 {
				res.Rows = rows
			} else {
				res.FallbackRaw = matchesText
			}
		}

		// 3. files string array
		if len(res.Rows) == 0 {
			if rawFiles, ok := parsed["files"].([]any); ok && len(rawFiles) > 0 {
				var copyLines []string
				for _, rf := range rawFiles {
					if f, ok := rf.(string); ok && strings.TrimSpace(f) != "" {
						f = strings.TrimSpace(f)
						res.Rows = append(res.Rows, searchMatchRow{Path: f})
						copyLines = append(copyLines, f)
					}
				}
				if len(copyLines) > 0 {
					res.CopyText = strings.Join(copyLines, "\n")
				}
			}
		}

		if !res.HasCount && len(res.Rows) > 0 {
			res.TotalCount = len(res.Rows)
			res.HasCount = true
		}
		if len(res.Rows) == 0 && res.FallbackRaw == "" && strings.TrimSpace(matchesText) == "" {
			// JSON search with zero matches (e.g. {"total_count":0,"files":[]})
			if !res.HasCount {
				res.FallbackRaw = strings.TrimSpace(rawText)
			}
		}
		return res
	}

	// Plain-text search output
	clean := strings.TrimSpace(rawText)
	if clean == "" {
		return res
	}
	res.CopyText = clean
	if !isRichWebSearchTool(toolName) {
		if rows := parsePlainTextSearchMatches(clean); len(rows) > 0 {
			res.Rows = rows
			res.TotalCount = len(rows)
			res.HasCount = true
			return res
		}
	}
	res.FallbackRaw = clean
	return res
}

// --- Directory Listing Parsing (#5) ---

type dirListEntry struct {
	Name      string
	FullPath  string
	IsDir     bool
	SizeLabel string
}

func joinDirChildPath(dirPath, name string) string {
	n := strings.TrimSpace(name)
	if n == "" {
		return ""
	}
	if isAbsoluteLocalFilePath(n) {
		return n
	}
	d := strings.TrimSpace(dirPath)
	if d == "" {
		return n
	}
	if strings.Contains(d, `\`) && !strings.Contains(d, "/") {
		return strings.TrimRight(d, `\`) + `\` + strings.ReplaceAll(strings.TrimSuffix(n, "/"), "/", `\`)
	}
	return path.Join(strings.ReplaceAll(d, `\`, "/"), strings.TrimSuffix(n, "/"))
}

func formatCompactByteSize(n int64) string {
	if n <= 0 {
		return ""
	}
	switch {
	case n >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	case n >= 1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func parseDirEntries(rawText string, parsed map[string]any, dirPath string) (entries []dirListEntry, hint string) {
	if parsed != nil {
		hint = firstStrFromMap(parsed, "hint", "_hint", "summary")
		addObjList := func(raw []any, forceDir bool) {
			for _, item := range raw {
				switch it := item.(type) {
				case string:
					s := strings.TrimSpace(it)
					if s == "" {
						continue
					}
					isDir := forceDir || strings.HasSuffix(s, "/") || strings.HasSuffix(s, `\`)
					name := strings.TrimRight(s, `/\`)
					entries = append(entries, dirListEntry{
						Name:     name,
						FullPath: joinDirChildPath(dirPath, name),
						IsDir:    isDir,
					})
				case map[string]any:
					name := firstStrFromMap(it, "name", "Name", "path", "Path")
					if name == "" {
						continue
					}
					isDir := forceDir
					if b, ok := it["is_dir"].(bool); ok {
						isDir = b
					} else if b, ok := it["isDir"].(bool); ok {
						isDir = b
					} else if typ := strings.ToLower(firstStrFromMap(it, "type", "kind")); typ == "dir" || typ == "directory" {
						isDir = true
					}
					var szLabel string
					if sz, ok := firstIntFromMap(it, "size", "sizeBytes", "size_bytes"); ok && sz > 0 {
						szLabel = formatCompactByteSize(int64(sz))
					}
					entries = append(entries, dirListEntry{
						Name:      strings.TrimRight(name, `/\`),
						FullPath:  joinDirChildPath(dirPath, name),
						IsDir:     isDir,
						SizeLabel: szLabel,
					})
				}
			}
		}
		if raw, ok := parsed["entries"].([]any); ok {
			addObjList(raw, false)
		}
		if raw, ok := parsed["items"].([]any); ok {
			addObjList(raw, false)
		}
		if raw, ok := parsed["dirs"].([]any); ok {
			addObjList(raw, true)
		}
		if raw, ok := parsed["files"].([]any); ok {
			addObjList(raw, false)
		}
		if len(entries) > 0 {
			return entries, hint
		}
	}

	clean := strings.TrimSpace(rawText)
	if clean == "" {
		return nil, ""
	}
	for _, rawLine := range strings.Split(strings.ReplaceAll(clean, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "Summary:") || strings.HasPrefix(line, "Total ") {
			if hint == "" {
				hint = line
			}
			continue
		}
		// Antigravity list_dir NDJSON lines: {"name":"timeline.go", "sizeBytes":"32179"}
		if strings.HasPrefix(line, "{") && strings.HasSuffix(line, "}") {
			var obj map[string]any
			if err := json.Unmarshal([]byte(line), &obj); err == nil && obj != nil {
				name := firstStrFromMap(obj, "name", "Name", "path")
				if name != "" {
					isDir, _ := obj["isDir"].(bool)
					if !isDir {
						isDir, _ = obj["is_dir"].(bool)
					}
					var szLabel string
					if sz, ok := firstIntFromMap(obj, "sizeBytes", "size", "size_bytes"); ok && sz > 0 {
						szLabel = formatCompactByteSize(int64(sz))
					}
					entries = append(entries, dirListEntry{
						Name:      strings.TrimRight(name, `/\`),
						FullPath:  joinDirChildPath(dirPath, name),
						IsDir:     isDir,
						SizeLabel: szLabel,
					})
					continue
				}
			}
		}
		// Plain-text entries: "- foo/", "[dir] bar", "d baz", "main.go"
		line = strings.TrimPrefix(line, "- ")
		line = strings.TrimPrefix(line, "* ")
		isDir := false
		if strings.HasPrefix(strings.ToLower(line), "[dir] ") {
			isDir = true
			line = strings.TrimSpace(line[6:])
		} else if strings.HasPrefix(line, "d ") && !strings.Contains(line[2:], " ") {
			isDir = true
			line = strings.TrimSpace(line[2:])
		}
		if strings.HasSuffix(line, "/") || strings.HasSuffix(line, `\`) {
			isDir = true
			line = strings.TrimRight(line, `/\`)
		}
		if line == "" {
			continue
		}
		entries = append(entries, dirListEntry{
			Name:     line,
			FullPath: joinDirChildPath(dirPath, line),
			IsDir:    isDir,
		})
	}
	return entries, hint
}

// --- Clean Collapsed Step Snippets (Transcript.tsx parity) ---

// summarizeTimelineStepSnippet produces a crisp, human-readable one-line summary for a
// collapsed timeline step row — NEVER dumping raw JSON envelopes like {"content":"1: ..."}.
func summarizeTimelineStepSnippet(st state.ProcessStep, workspace string) string {
	detail := strings.TrimSpace(st.Detail)
	payload := st.ToolPayload
	toolName := strings.TrimSpace(st.ToolName)

	// 1. Image steps
	if strings.TrimSpace(st.ImagePath) != "" {
		if q := strings.TrimSpace(st.ImageQuestion); q != "" {
			return firstLineSnippet(q, 72)
		}
		if sub := shortenStepImageDir(st.ImagePath, workspace); sub != "" {
			return sub
		}
		if detail != "" && !isBinaryImagePlaceholder(detail) && parseJSONMap(detail) == nil {
			return firstLineSnippet(detail, 72)
		}
		return ""
	}

	parsed := parseJSONMap(detail)

	// 2. Structured search steps
	if (parsed != nil && isSearchJSON(parsed)) || isRichSearchTool(toolName) {
		res := parseSearchResults(toolName, detail, parsed, payload)
		if res.HasCount {
			if res.Truncated {
				return fmt.Sprintf("共 %d 项匹配 · 已截断", res.TotalCount)
			}
			return fmt.Sprintf("共 %d 项匹配", res.TotalCount)
		}
		if res.SearchDir != "" {
			return shortenDirPath(res.SearchDir, workspace)
		}
		if parsed != nil {
			return ""
		}
		return firstLineSnippet(detail, 72)
	}

	// 3. Structured & plain-text file reads (never dump raw JSON or source code!)
	if _, isReadJSON := hasReadFileJSONContent(parsed); isReadJSON || isRichReadTool(toolName) {
		fp := firstStrFromMap(payload, "path", "Path", "AbsolutePath", "File", "TargetFile", "Uri", "Url")
		if fp == "" && parsed != nil {
			fp = firstStrFromMap(parsed, "path", "file", "Path")
		}
		_, relDir := shortenDisplayPath(fp, workspace)
		totalLines, hasTotal := firstIntFromMap(parsed, "total_lines")
		switch {
		case relDir != "" && hasTotal && totalLines > 0:
			return fmt.Sprintf("%s · 共 %d 行", relDir, totalLines)
		case relDir != "":
			return relDir
		case hasTotal && totalLines > 0:
			return fmt.Sprintf("共 %d 行", totalLines)
		default:
			return ""
		}
	}

	// 4. Directory listing
	if isRichListDirTool(toolName) {
		dirPath := firstStrFromMap(payload, "DirectoryPath", "directory", "path", "Path", "AbsolutePath")
		entries, _ := parseDirEntries(detail, parsed, dirPath)
		shortDir := shortenDirPath(dirPath, workspace)
		switch {
		case shortDir != "" && len(entries) > 0:
			return fmt.Sprintf("%s · 共 %d 项", shortDir, len(entries))
		case len(entries) > 0:
			return fmt.Sprintf("共 %d 项", len(entries))
		case shortDir != "":
			return shortDir
		default:
			return ""
		}
	}

	// 5. Any other JSON output: extract a clean human summary if present, never dump raw `{...}`
	if parsed != nil {
		if msg := firstStrFromMap(parsed, "summary", "message", "hint", "_hint", "error"); msg != "" {
			return firstLineSnippet(msg, 80)
		}
		return ""
	}

	// 6. Plain-text output
	if detail != "" {
		return firstLineSnippet(detail, 90)
	}

	// 7. No output, payload-only step (e.g. invoke_subagent)
	if len(payload) > 0 {
		if hint := firstStrFromMap(payload, "Prompt", "prompt", "Description", "brief", "summary", "Message", "text"); hint != "" {
			return firstLineSnippet(hint, 72)
		}
	}
	return ""
}

// --- Test hook & Sidecar jump helper ---

var (
	timelineRichJumpHookMu sync.RWMutex
	timelineRichJumpHook   func(path string, line, endLine int)
)

func setTimelineRichJumpHook(fn func(path string, line, endLine int)) {
	timelineRichJumpHookMu.Lock()
	timelineRichJumpHook = fn
	timelineRichJumpHookMu.Unlock()
}

func (v *View) openToolFileInSidecarAtLine(rawPath string, line, endLine int) {
	timelineRichJumpHookMu.RLock()
	hook := timelineRichJumpHook
	timelineRichJumpHookMu.RUnlock()
	if hook != nil {
		hook(rawPath, line, endLine)
	}
	v.openSidecarForPathAtLine(rawPath, line, endLine)
}

func (v *View) setStepOutputFlag(key string, val bool) {
	if v.expandedStepOutputs == nil {
		v.expandedStepOutputs = make(map[string]bool)
	}
	v.expandedStepOutputs[key] = val
	v.streamRev.Bump()
}

// --- Shared Rich Card Chrome Helpers ---

func richCardHeaderBg(p theme.Palette) style.Color {
	if p.Dark {
		return style.Hex("#24272F")
	}
	return style.Hex("#F6F5F0")
}

func richHintBg(p theme.Palette) style.Color {
	if p.Dark {
		return style.Hex("#1A1C22")
	}
	return style.Hex("#FAF9F5")
}

func (v *View) renderRichBadge(text string, bg, fg style.Color, maxW float32) {
	box := ui.Box().
		Style(style.Padding(1, 6), style.Radius(4), style.Background(bg), style.NoShrink(true))
	box.Children(func() {
		attrs := []style.Attr{
			style.Font("monospace"),
			style.FontSize(10.5),
			style.FontWeight(550),
			style.TextColor(fg),
			style.SingleLine(true),
		}
		if maxW > 0 {
			attrs = append(attrs, style.Ellipsis("…"), style.MaxWidth(maxW))
		}
		ui.Text(text).Style(attrs...)
	})
}

func (v *View) renderRichActionBtn(p theme.Palette, key, iconName, text, label, tip string, muted bool, onClick func()) {
	attrs := []style.Attr{
		style.Height(22),
		style.Padding(0, 7),
		style.Gap(4),
		style.Radius(5),
		style.Align(style.Center),
		style.Cursor(style.CursorPointer),
		style.NoShrink(true),
		style.BorderWidth(1),
		style.Hover(style.Background(p.CardHover)),
	}
	if muted {
		attrs = append(attrs, style.BorderColor(p.Border.Alpha(0.8)))
	} else {
		attrs = append(attrs, style.BorderColor(p.Border), style.Background(p.CardBg))
	}
	btn := ui.Row().Key(key).Group().Style(attrs...)
	if label != "" {
		btn.Label(label)
	}
	if tip != "" {
		btn.Tooltip(tip)
	}
	fg := p.Ink
	icCol := p.Muted
	if muted {
		fg = p.Muted
		icCol = p.Subtle
	}
	btn.Children(func() {
		if iconName != "" {
			if svg := theme.Icon(iconName); svg != nil {
				ui.Icon(svg).Style(
					style.Width(11.5),
					style.Height(11.5),
					style.TextColor(icCol),
					style.GroupHover(style.TextColor(p.Ink)),
					style.NoShrink(true),
				)
			}
		}
		if text != "" {
			ui.Text(text).Style(
				style.FontSize(11),
				style.FontWeight(550),
				style.TextColor(fg),
				style.GroupHover(style.TextColor(p.Ink)),
				style.SingleLine(true),
			)
		}
	})
	if onClick != nil {
		btn.OnClick(onClick)
	}
}

func (v *View) renderRichRawToggleBtn(p theme.Palette, stepKey, stepID string, isRaw bool, onClick func()) {
	if isRaw {
		v.renderRichActionBtn(p, "step-raw-back-"+stepKey, "", "返回视图", "返回视图 "+stepID, "返回结构化视图", false, onClick)
		return
	}
	v.renderRichActionBtn(p, "step-raw-open-"+stepKey, "", "JSON", "查看原始 JSON "+stepID, "查看原始 JSON 数据", true, onClick)
}

// --- Master Step Detail Dispatcher (1:1 ToolOutputBlock.tsx) ---

func (v *View) renderTimelineStepDetail(p theme.Palette, snap *viewSnapshot, stepKey string, step state.ProcessStep, isThinking bool) {
	fullOut := strings.TrimSpace(step.Detail)
	rawKey := "raw::" + stepKey

	// Thinking step: clean prose / monospace block
	if isThinking {
		v.renderTimelineStepPlainBox(p, stepKey, fullOut)
		return
	}

	// Explicit opt-in Raw JSON / debug view (ToolOutputBlock.tsx:323-345)
	if v.expandedStepOutputs[rawKey] {
		v.renderTimelineStepRawJSON(p, stepKey, step, fullOut)
		return
	}

	var ws string
	if snap != nil {
		ws = snap.Session.Workspace
	}
	payload := step.ToolPayload
	toolName := strings.TrimSpace(step.ToolName)
	parsed := parseJSONMap(fullOut)
	filePath := firstStrFromMap(payload, "path", "Path", "AbsolutePath", "File", "TargetFile", "DirectoryPath", "image_url", "image_path", "imagePath", "imageUrl", "Uri", "Url")

	// #1 Image Preview (read_file/view_file on images, imageView, vision_analyze)
	imgPath := strings.TrimSpace(step.ImagePath)
	if imgPath == "" && filePath != "" && (isRichImageTool(toolName) || (isRichReadTool(toolName) && isImagePathOrDataURI(filePath))) {
		imgPath = filePath
	}
	if imgPath != "" {
		stCopy := step
		stCopy.ImagePath = imgPath
		if stCopy.ImageQuestion == "" {
			stCopy.ImageQuestion = firstStrFromMap(payload, "question", "Question")
		}
		v.renderTimelineStepImagePreview(p, snap, stepKey, stCopy, fullOut)
		return
	}

	// #2 Structured Search (JSON or plain-text search_files/fileSearch/grep/grep_search/find_by_name/search_web/SearchContext)
	if (parsed != nil && isSearchJSON(parsed)) || isRichSearchTool(toolName) {
		v.renderTimelineStepSearchCard(p, ws, stepKey, step, fullOut, parsed)
		return
	}

	// #3 & #4 Structured File Read (JSON {"content": "..."} OR plain-text read_file/view_file)
	if content, ok := hasReadFileJSONContent(parsed); ok {
		v.renderTimelineStepFileReadCard(p, ws, stepKey, step, content, parsed, true)
		return
	}
	if isRichReadTool(toolName) && (filePath != "" || fullOut != "") {
		v.renderTimelineStepFileReadCard(p, ws, stepKey, step, strings.TrimRight(step.Detail, "\r\n"), nil, false)
		return
	}

	// #5 Directory Listing (list_dir)
	if isRichListDirTool(toolName) {
		v.renderTimelineStepDirCard(p, ws, stepKey, step, fullOut, parsed)
		return
	}

	// #6 Generic Fallback (shell command + clean output + deduplicated parameter card)
	v.renderTimelineStepGenericCard(p, stepKey, step, fullOut, parsed)
}

// --- Raw Debug View (ToolOutputBlock.tsx:323-345) ---

func (v *View) renderTimelineStepRawJSON(p theme.Palette, stepKey string, step state.ProcessStep, fullOut string) {
	var payloadJSON string
	if len(step.ToolPayload) > 0 {
		if b, err := json.MarshalIndent(step.ToolPayload, "", "  "); err == nil {
			payloadJSON = string(b)
		}
	}
	outExpanded := v.expandedStepOutputs["rawout::"+stepKey]

	ui.Column().Key("step-raw-card-"+stepKey).
		Style(style.Width(style.Percent(100)), style.Radius(8), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Overflow(style.Clip)).
		Children(func() {
			// Header: code icon + 原始数据 + [复制] + [返回视图]
			ui.Row().
				Style(style.Width(style.Percent(100)), style.Padding(6, 10), style.Gap(6), style.Align(style.Center), style.Background(richCardHeaderBg(p)), style.BorderColor(p.Border), style.BorderWidth(0, 0, 1, 0)).
				Children(func() {
					svgIcon("code", 13, p.Muted)
					ui.Text("原始数据").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true), style.NoShrink(true))
					ui.Spacer()
					if fullOut != "" || payloadJSON != "" {
						v.renderRichActionBtn(p, "step-raw-copy-"+stepKey, "copy", "复制", "复制原始数据 "+step.ID, "复制原始数据", false, func() {
							var parts []string
							if fullOut != "" {
								parts = append(parts, fullOut)
							}
							if payloadJSON != "" {
								parts = append(parts, payloadJSON)
							}
							writeClipboardText(strings.Join(parts, "\n\n"))
							v.store.PushToast("已复制原始数据", state.ToastSuccess, 2*time.Second)
						})
					}
					v.renderRichRawToggleBtn(p, stepKey, step.ID, true, func() {
						v.setStepOutputFlag("raw::"+stepKey, false)
					})
				})

			// Raw text output
			if fullOut != "" {
				disp, totalLines, trunc := truncateToolOutput(fullOut, outExpanded)
				ui.Column().Style(style.Width(style.Percent(100)), style.Padding(8, 10), style.Gap(5), style.Background(p.CodeBg)).Children(func() {
					ui.Text(disp).
						Style(style.Font("monospace"), style.FontSize(11.5), style.LineHeight(1.45), style.TextColor(p.Ink)).
						Selectable()

					if trunc || outExpanded {
						v.renderExpandLinesToggle(p, "rawout::"+stepKey, outExpanded, totalLines, "行", "展开全部输出", "收起输出")
					}
				})
			}

			// Raw payload JSON
			if payloadJSON != "" {
				colAttrs := []style.Attr{
					style.Width(style.Percent(100)),
					style.Padding(8, 10),
					style.Background(p.CodeBg),
				}
				if fullOut != "" {
					colAttrs = append(colAttrs, style.BorderWidth(1, 0, 0, 0), style.BorderColor(p.Border))
				}
				ui.Column().Style(colAttrs...).Children(func() {
					ui.Text(payloadJSON).
						Style(style.Font("monospace"), style.FontSize(11.5), style.LineHeight(1.45), style.TextColor(p.Muted)).
						Selectable()
				})
			}
		})
}

// --- #2 Structured Search Card ---

func (v *View) renderTimelineStepSearchCard(p theme.Palette, ws, stepKey string, step state.ProcessStep, fullOut string, parsed map[string]any) {
	res := parseSearchResults(step.ToolName, fullOut, parsed, step.ToolPayload)
	deduped := dedupeToolPayload(step.ToolPayload)
	outExpanded := v.expandedStepOutputs[stepKey]
	shortDir := shortenDirPath(res.SearchDir, ws)

	ui.Column().Key("step-search-card-"+stepKey).
		Style(style.Width(style.Percent(100)), style.Radius(8), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Overflow(style.Clip)).
		Children(func() {
			// Header: search icon + 搜索结果 + query badge + count pill + truncated pill + dir + [复制] + [JSON]
			ui.Row().
				Style(style.Width(style.Percent(100)), style.Padding(6, 10), style.Gap(6), style.Align(style.Center), style.Background(richCardHeaderBg(p)), style.BorderColor(p.Border), style.BorderWidth(0, 0, 1, 0)).
				Children(func() {
					svgIcon("search", 13, p.Muted)
					ui.Text("搜索结果").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true), style.NoShrink(true))
					if res.Query != "" {
						v.renderRichBadge(res.Query, p.BlueSoft, p.Blue, 220)
					}
					if res.HasCount {
						v.renderRichBadge(fmt.Sprintf("共 %d 项", res.TotalCount), p.WellBg, p.Muted, 0)
					}
					if res.Truncated {
						v.renderRichBadge("已截断", p.AmberSoft, p.Amber, 0)
					}
					if shortDir != "" {
						ui.Text(shortDir).
							Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
					} else {
						ui.Spacer()
					}
					if strings.TrimSpace(res.CopyText) != "" {
						v.renderRichActionBtn(p, "step-search-copy-"+stepKey, "copy", "复制", "复制搜索结果 "+step.ID, "复制搜索结果", false, func() {
							writeClipboardText(res.CopyText)
							v.store.PushToast("已复制搜索结果", state.ToastSuccess, 2*time.Second)
						})
					}
					if parsed != nil || len(step.ToolPayload) > 0 {
						v.renderRichRawToggleBtn(p, stepKey, step.ID, false, func() {
							v.setStepOutputFlag("raw::"+stepKey, true)
						})
					}
				})

			// Body: clickable file:line match rows, plain fallback, or deduped params
			switch {
			case len(res.Rows) > 0:
				const maxVisibleRows = 20
				visible := res.Rows
				hasMore := false
				if !outExpanded && len(visible) > maxVisibleRows {
					visible = visible[:maxVisibleRows]
					hasMore = true
				}
				ui.Column().Style(style.Width(style.Percent(100))).Children(func() {
					for idx, mr := range visible {
						mr := mr
						name, relDir := shortenDisplayPath(mr.Path, ws)
						if name == "" {
							name = mr.Path
						}
						locText := name
						tip := mr.Path
						if mr.Line > 0 {
							locText = fmt.Sprintf("%s:%d", name, mr.Line)
							tip = fmt.Sprintf("%s:%d", mr.Path, mr.Line)
						}
						chipMeta := classifyFileChip(name, "")
						rowAttrs := []style.Attr{
							style.Width(style.Percent(100)),
							style.Padding(5, 10),
							style.Gap(6),
							style.Align(style.Center),
							style.Cursor(style.CursorPointer),
							style.Hover(style.Background(p.CardHover)),
						}
						if idx < len(visible)-1 {
							rowAttrs = append(rowAttrs, style.BorderWidth(0, 0, 1, 0), style.BorderColor(p.Border.Alpha(0.45)))
						}
						row := ui.Row().Key(fmt.Sprintf("step-sr-%s-%d", stepKey, idx)).
							Style(rowAttrs...).
							Tooltip(tip + " — 点击在右侧栏打开").
							Label("打开搜索结果 " + locText)
						row.Children(func() {
							svgIcon(chipMeta.SVGIcon, 12, accentColorForFileChip(p, chipMeta.AccentKind))
							ui.Text(locText).
								Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Blue), style.SingleLine(true), style.NoShrink(true))
							if relDir != "" {
								ui.Text(relDir).
									Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(180), style.Shrink(1), style.MinWidth(0))
							}
							if mr.Content != "" {
								ui.Text(mr.Content).
									Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
							} else {
								ui.Spacer()
							}
						})
						row.OnClick(func() {
							v.openToolFileInSidecarAtLine(mr.Path, mr.Line, 0)
						})
					}
					if hasMore || outExpanded {
						ui.Box().
							Style(style.Width(style.Percent(100)), style.Padding(5, 10), style.BorderColor(p.Border.Alpha(0.5)), style.BorderWidth(1, 0, 0, 0)).
							Children(func() {
								v.renderExpandLinesToggle(p, stepKey, outExpanded, len(res.Rows), "项", "展开全部匹配", "收起匹配")
							})
					}
				})
			case res.FallbackRaw != "":
				disp, totalLines, trunc := truncateToolOutput(res.FallbackRaw, outExpanded)
				ui.Column().Style(style.Width(style.Percent(100)), style.Padding(8, 10), style.Gap(5), style.Background(p.CodeBg)).Children(func() {
					ui.Text(disp).
						Style(style.Font("monospace"), style.FontSize(11.5), style.LineHeight(1.48), style.TextColor(p.Ink)).
						Selectable()

					if trunc || outExpanded {
						v.renderExpandLinesToggle(p, stepKey, outExpanded, totalLines, "行", "展开全部输出", "收起输出")
					}
				})
			case res.HasCount && res.TotalCount == 0:
				ui.Box().Style(style.Width(style.Percent(100)), style.Padding(8, 10)).Children(func() {
					ui.Text("未找到匹配结果").Style(style.FontSize(11.5), style.TextColor(p.Subtle), style.SingleLine(true))
				})
			case len(deduped) > 0:
				v.renderToolParamTable(p, stepKey, deduped, 0, 0)
			}

			// Optional truncation / server hint footer
			if res.Hint != "" {
				ui.Box().
					Style(style.Width(style.Percent(100)), style.Padding(6, 10), style.Background(richHintBg(p)), style.BorderColor(p.Border), style.BorderWidth(1, 0, 0, 0)).
					Children(func() {
						ui.Text(res.Hint).Style(style.FontSize(11), style.LineHeight(1.4), style.TextColor(p.Muted)).Selectable()
					})
			}
		})
}

// --- #3 & #4 Structured File Read Card ---

func (v *View) renderTimelineStepFileReadCard(p theme.Palette, ws, stepKey string, step state.ProcessStep, codeContent string, parsed map[string]any, isJSONEnvelope bool) {
	payload := step.ToolPayload
	filePath := firstStrFromMap(payload, "path", "Path", "AbsolutePath", "File", "TargetFile", "Uri", "Url")
	if filePath == "" && parsed != nil {
		filePath = firstStrFromMap(parsed, "path", "file", "Path")
	}
	startLine, hasStart := firstIntFromMap(payload, "start_line", "StartLine", "offset")
	endLine, hasEnd := firstIntFromMap(payload, "end_line", "EndLine")
	totalLines, hasTotalLines := firstIntFromMap(parsed, "total_lines")
	truncated, _ := parsed["truncated"].(bool)
	hint := firstStrFromMap(parsed, "hint", "_hint")

	name := "文件读取内容"
	relDir := ""
	if filePath != "" {
		n, d := shortenDisplayPath(filePath, ws)
		if n != "" {
			name = n
		}
		relDir = d
	}
	chipMeta := classifyFileChip(name, "")
	var lineRangeBadge string
	if hasStart && startLine > 0 {
		if hasEnd && endLine >= startLine {
			lineRangeBadge = fmt.Sprintf(":%d-%d", startLine, endLine)
		} else {
			lineRangeBadge = fmt.Sprintf(":%d+", startLine)
		}
	}

	outExpanded := v.expandedStepOutputs[stepKey]
	hasCode := strings.TrimSpace(codeContent) != ""

	ui.Column().Key("step-file-card-"+stepKey).
		Style(style.Width(style.Percent(100)), style.Radius(8), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Overflow(style.Clip)).
		Children(func() {
			// Header: file icon + clickable filename + :start-end badge + total lines + truncated + relative dir + [打开文件] + [复制] + [JSON]
			ui.Row().
				Style(style.Width(style.Percent(100)), style.Padding(6, 10), style.Gap(6), style.Align(style.Center), style.Background(richCardHeaderBg(p)), style.BorderColor(p.Border), style.BorderWidth(0, 0, 1, 0)).
				Children(func() {
					svgIcon(chipMeta.SVGIcon, 13, accentColorForFileChip(p, chipMeta.AccentKind))
					if filePath != "" {
						nameBtn := ui.Row().Key("step-file-name-"+stepKey).Group().
							Style(
								style.Align(style.Center), style.Radius(4), style.Padding(1, 3),
								style.Hover(style.Background(p.CardHover)),
								style.Cursor(style.CursorPointer), style.Shrink(1), style.MinWidth(0),
							).
							Tooltip("在右侧栏打开：" + filePath).
							Label("打开文件名 " + name)
						nameBtn.Children(func() {
							ui.Text(name).
								Style(
									style.Font("monospace"), style.FontSize(12), style.FontWeight(600),
									style.TextColor(p.Ink), style.GroupHover(style.TextColor(p.Blue)),
									style.SingleLine(true), style.Ellipsis("…"),
								)
						})
						nameBtn.OnClick(func() {
							v.openToolFileInSidecarAtLine(filePath, startLine, endLine)
						})
					} else {
						ui.Text(name).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true), style.NoShrink(true))
					}

					if lineRangeBadge != "" {
						v.renderRichBadge(lineRangeBadge, p.BlueSoft, p.Blue, 0)
					}
					if hasTotalLines && totalLines > 0 {
						v.renderRichBadge(fmt.Sprintf("共 %d 行", totalLines), p.WellBg, p.Muted, 0)
					}
					if truncated {
						v.renderRichBadge("部分截断", p.AmberSoft, p.Amber, 0)
					}
					if relDir != "" {
						ui.Text(relDir).
							Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
					} else {
						ui.Spacer()
					}

					if filePath != "" {
						v.renderRichActionBtn(p, "step-file-open-"+stepKey, "external-link", "打开文件", "打开文件 "+name, "在右侧栏打开文件并定位到行号", false, func() {
							v.openToolFileInSidecarAtLine(filePath, startLine, endLine)
						})
					}
					copyTarget := codeContent
					copyToast := "已复制文件内容"
					if !hasCode && filePath != "" {
						copyTarget = filePath
						copyToast = "已复制文件路径"
					}
					if strings.TrimSpace(copyTarget) != "" {
						v.renderRichActionBtn(p, "step-file-copy-"+stepKey, "copy", "复制", "复制文件 "+name, copyToast, false, func() {
							writeClipboardText(copyTarget)
							v.store.PushToast(copyToast, state.ToastSuccess, 2*time.Second)
						})
					}
					if isJSONEnvelope || len(payload) > 0 {
						v.renderRichRawToggleBtn(p, stepKey, step.ID, false, func() {
							v.setStepOutputFlag("raw::"+stepKey, true)
						})
					}
				})

			// Body: clean monospaced code block with line-expand toggle, OR clean path strip
			if hasCode {
				disp, lineCnt, trunc := truncateToolOutput(codeContent, outExpanded)
				ui.Column().
					Style(style.Width(style.Percent(100)), style.Padding(8, 10), style.Gap(6), style.Background(p.CodeBg)).
					Children(func() {
						ui.Text(disp).
							Style(style.Font("monospace"), style.FontSize(11.5), style.LineHeight(1.5), style.TextColor(p.Ink)).
							Selectable()

						if trunc || outExpanded {
							v.renderExpandLinesToggle(p, stepKey, outExpanded, lineCnt, "行", "展开全部内容", "收起内容")
						}
					})
			} else if filePath != "" {
				ui.Row().
					Style(style.Width(style.Percent(100)), style.Padding(7, 10), style.Gap(10), style.Align(style.Center)).
					Children(func() {
						ui.Text("路径").Style(style.FontSize(11.5), style.FontWeight(550), style.TextColor(p.Subtle), style.SingleLine(true), style.NoShrink(true))
						ui.Text(filePath).
							Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(p.Muted), style.Grow(1), style.MinWidth(0)).Selectable()
					})
			}

			if hint != "" {
				ui.Box().
					Style(style.Width(style.Percent(100)), style.Padding(6, 10), style.Background(richHintBg(p)), style.BorderColor(p.Border), style.BorderWidth(1, 0, 0, 0)).
					Children(func() {
						ui.Text(hint).Style(style.FontSize(11), style.LineHeight(1.4), style.TextColor(p.Muted)).Selectable()
					})
			}
		})
}

// --- #5 Directory Listing Card ---

func (v *View) renderTimelineStepDirCard(p theme.Palette, ws, stepKey string, step state.ProcessStep, fullOut string, parsed map[string]any) {
	dirPath := firstStrFromMap(step.ToolPayload, "DirectoryPath", "directory", "path", "Path", "AbsolutePath")
	shortDir := shortenDirPath(dirPath, ws)
	entries, hint := parseDirEntries(fullOut, parsed, dirPath)
	deduped := dedupeToolPayload(step.ToolPayload)
	outExpanded := v.expandedStepOutputs[stepKey]

	ui.Column().Key("step-dir-card-"+stepKey).
		Style(style.Width(style.Percent(100)), style.Radius(8), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Overflow(style.Clip)).
		Children(func() {
			// Header: folder icon + 目录内容 + dir path + count pill + [复制] + [JSON]
			ui.Row().
				Style(style.Width(style.Percent(100)), style.Padding(6, 10), style.Gap(6), style.Align(style.Center), style.Background(richCardHeaderBg(p)), style.BorderColor(p.Border), style.BorderWidth(0, 0, 1, 0)).
				Children(func() {
					svgIcon("folder", 13, p.Amber)
					ui.Text("目录内容").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true), style.NoShrink(true))
					if len(entries) > 0 {
						v.renderRichBadge(fmt.Sprintf("共 %d 项", len(entries)), p.WellBg, p.Muted, 0)
					}
					if shortDir != "" {
						ui.Text(shortDir).
							Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
					} else {
						ui.Spacer()
					}
					if fullOut != "" {
						v.renderRichActionBtn(p, "step-dir-copy-"+stepKey, "copy", "复制", "复制目录列表 "+step.ID, "复制目录列表", false, func() {
							writeClipboardText(fullOut)
							v.store.PushToast("已复制目录内容", state.ToastSuccess, 2*time.Second)
						})
					}
					if parsed != nil || len(step.ToolPayload) > 0 {
						v.renderRichRawToggleBtn(p, stepKey, step.ID, false, func() {
							v.setStepOutputFlag("raw::"+stepKey, true)
						})
					}
				})

			// Structured entry list
			if len(entries) > 0 {
				const maxVisibleEntries = 24
				visible := entries
				hasMore := false
				if !outExpanded && len(visible) > maxVisibleEntries {
					visible = visible[:maxVisibleEntries]
					hasMore = true
				}
				ui.Column().Style(style.Width(style.Percent(100))).Children(func() {
					for idx, ent := range visible {
						ent := ent
						clickable := !ent.IsDir && ent.FullPath != ""
						rowAttrs := []style.Attr{
							style.Width(style.Percent(100)),
							style.Padding(4, 10),
							style.Gap(7),
							style.Align(style.Center),
						}
						if idx < len(visible)-1 {
							rowAttrs = append(rowAttrs, style.BorderWidth(0, 0, 1, 0), style.BorderColor(p.Border.Alpha(0.4)))
						}
						if clickable {
							rowAttrs = append(rowAttrs,
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(p.CardHover)),
							)
						}
						row := ui.Row().Key(fmt.Sprintf("step-dir-ent-%s-%d", stepKey, idx)).Style(rowAttrs...)
						if clickable {
							row.Tooltip("在右侧栏打开：" + ent.FullPath).
								Label("打开目录项 " + ent.Name)
						}
						row.Children(func() {
							if ent.IsDir {
								svgIcon("folder", 12, p.Amber)
								ui.Text(ent.Name+"/").
									Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
							} else {
								cm := classifyFileChip(ent.Name, "")
								svgIcon(cm.SVGIcon, 12, accentColorForFileChip(p, cm.AccentKind))
								ui.Text(ent.Name).
									Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
							}
							if ent.SizeLabel != "" {
								ui.Text(ent.SizeLabel).
									Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true), style.NoShrink(true))
							}
						})
						if clickable {
							row.OnClick(func() {
								v.openToolFileInSidecarAtLine(ent.FullPath, 0, 0)
							})
						}
					}
					if hasMore || outExpanded {
						ui.Box().
							Style(style.Width(style.Percent(100)), style.Padding(5, 10), style.BorderColor(p.Border.Alpha(0.5)), style.BorderWidth(1, 0, 0, 0)).
							Children(func() {
								v.renderExpandLinesToggle(p, stepKey, outExpanded, len(entries), "项", "展开全部项目", "收起项目")
							})
					}
				})
			} else if len(deduped) > 0 {
				v.renderToolParamTable(p, stepKey, deduped, 0, 0)
			} else if fullOut != "" {
				v.renderTimelineStepPlainBox(p, stepKey, fullOut)
			}

			if hint != "" {
				ui.Box().
					Style(style.Width(style.Percent(100)), style.Padding(6, 10), style.Background(richHintBg(p)), style.BorderColor(p.Border), style.BorderWidth(1, 0, 0, 0)).
					Children(func() {
						ui.Text(hint).Style(style.FontSize(11), style.LineHeight(1.4), style.TextColor(p.Muted)).Selectable()
					})
			}
		})
}

// --- #6 Generic Fallback + Deduplicated Parameter Card ---

func (v *View) renderTimelineStepGenericCard(p theme.Palette, stepKey string, step state.ProcessStep, fullOut string, parsed map[string]any) {
	cmd := strings.TrimSpace(step.Command)
	deduped := dedupeToolPayload(step.ToolPayload)
	startLine, _ := firstIntFromMap(step.ToolPayload, "start_line", "StartLine", "offset")
	endLine, _ := firstIntFromMap(step.ToolPayload, "end_line", "EndLine")
	outExpanded := v.expandedStepOutputs[stepKey]
	paramsKey := "params::" + stepKey
	showParams := v.expandedStepOutputs[paramsKey]

	// Case A: Shell command OR non-empty text output
	if cmd != "" || fullOut != "" {
		// Filter out redundant command entry in the expandable params list when command is already rendered.
		extraParams := deduped
		if cmd != "" && len(deduped) > 0 {
			filtered := make([]toolParamEntry, 0, len(deduped))
			for _, e := range deduped {
				if e.Key == "command" {
					continue
				}
				filtered = append(filtered, e)
			}
			extraParams = filtered
		}

		ui.Column().Key("step-gen-wrap-"+stepKey).Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
			ui.Column().
				Style(style.Width(style.Percent(100)), style.Padding(8, 10), style.Gap(6), style.Radius(7), style.Background(p.CodeBg), style.BorderWidth(1), style.BorderColor(p.CodeBorder)).
				Children(func() {
					if cmd != "" {
						ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Start)).Children(func() {
							ui.Text("$ "+cmd).
								Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0)).Selectable()

							cpBtn := ui.Box().
								Style(
									style.Width(20), style.Height(20), style.Align(style.Center), style.Justify(style.Center),
									style.Radius(5), style.Hover(style.Background(p.CardHover)),
									style.Cursor(style.CursorPointer), style.NoShrink(true),
								).
								Tooltip("复制命令与输出").
								Label("复制输出")
							cpBtn.Children(func() {
								svgIcon("copy", 11.5, p.Subtle)
							})
							cpBtn.OnClick(func() {
								content := "$ " + cmd
								if fullOut != "" {
									content += "\n" + fullOut
								}
								writeClipboardText(content)
								v.store.PushToast("已复制工具输出", state.ToastSuccess, 2*time.Second)
							})
						})
					}
					if fullOut != "" {
						disp, totalLines, trunc := truncateToolOutput(fullOut, outExpanded)
						ui.Text(disp).
							Style(style.Font("monospace"), style.FontSize(11.5), style.LineHeight(1.45), style.TextColor(p.Muted)).
							Selectable()

						if trunc || outExpanded {
							v.renderExpandLinesToggle(p, stepKey, outExpanded, totalLines, "行", "展开全部输出", "收起输出")
						}
					}
				})

			if len(extraParams) > 0 || parsed != nil || len(step.ToolPayload) > 0 {
				ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
					if len(extraParams) > 0 {
						lbl := fmt.Sprintf("查看参数 (%d)", len(extraParams))
						if showParams {
							lbl = "收起参数"
						}
						v.renderRichActionBtn(p, "step-params-toggle-"+stepKey, "sliders", lbl, lbl+" "+step.ID, "展开或收起结构化调用参数", true, func() {
							v.setStepOutputFlag(paramsKey, !showParams)
						})
					}
					if len(step.ToolPayload) > 0 || parsed != nil {
						v.renderRichRawToggleBtn(p, stepKey, step.ID, false, func() {
							v.setStepOutputFlag("raw::"+stepKey, true)
						})
					}
				})
			}

			if showParams && len(extraParams) > 0 {
				ui.Column().
					Style(style.Width(style.Percent(100)), style.Radius(8), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Overflow(style.Clip)).
					Children(func() {
						v.renderToolParamTable(p, stepKey, extraParams, startLine, endLine)
					})
			}
		})
		return
	}

	// Case B: Payload-only (no text output) -> crisp Chinese key-value parameter card + [JSON] toggle
	if len(deduped) > 0 || len(step.ToolPayload) > 0 {
		ui.Column().Key("step-kv-card-"+stepKey).
			Style(style.Width(style.Percent(100)), style.Radius(8), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Overflow(style.Clip)).
			Children(func() {
				ui.Row().
					Style(style.Width(style.Percent(100)), style.Padding(6, 10), style.Gap(6), style.Align(style.Center), style.Background(richCardHeaderBg(p)), style.BorderColor(p.Border), style.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						svgIcon("sliders", 12.5, p.Muted)
						ui.Text("调用参数").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true), style.NoShrink(true))
						ui.Spacer()
						v.renderRichRawToggleBtn(p, stepKey, step.ID, false, func() {
							v.setStepOutputFlag("raw::"+stepKey, true)
						})
					})
				if len(deduped) > 0 {
					v.renderToolParamTable(p, stepKey, deduped, startLine, endLine)
				}
			})
	}
}

func (v *View) renderToolParamTable(p theme.Palette, stepKey string, entries []toolParamEntry, startLine, endLine int) {
	ui.Column().Style(style.Width(style.Percent(100)), style.Padding(2, 0)).Children(func() {
		for idx, entry := range entries {
			entry := entry
			valStr := formatToolParamValue(entry.Value)
			rowAttrs := []style.Attr{
				style.Width(style.Percent(100)),
				style.Padding(5, 10),
				style.Gap(10),
				style.Align(style.Start),
			}
			if idx < len(entries)-1 {
				rowAttrs = append(rowAttrs, style.BorderWidth(0, 0, 1, 0), style.BorderColor(p.Border.Alpha(0.45)))
			}
			ui.Row().Key(fmt.Sprintf("step-kv-%s-%s", stepKey, entry.Key)).
				Style(rowAttrs...).
				Children(func() {
					ui.Text(entry.Label).
						Style(style.Width(76), style.FontSize(11.5), style.FontWeight(550), style.TextColor(p.Subtle), style.SingleLine(true), style.Ellipsis("…"), style.NoShrink(true))

					isPathLike := (entry.Key == "path" || entry.Key == "ScriptPath")
					if _, isStr := entry.Value.(string); isPathLike && isStr && strings.TrimSpace(valStr) != "" {
						link := ui.Box().Key(fmt.Sprintf("step-kv-link-%s-%s", stepKey, entry.Key)).
							Style(
								style.Grow(1), style.MinWidth(0), style.Radius(4),
								style.Hover(style.Background(p.CardHover)),
								style.Cursor(style.CursorPointer),
							).
							Tooltip("在右侧栏打开：" + valStr).
							Label("打开参数路径 " + baseNameOfPath(valStr))
						link.Children(func() {
							ui.Text(valStr).
								Style(style.Font("monospace"), style.FontSize(11.5), style.LineHeight(1.45), style.TextColor(p.Blue))
						})
						link.OnClick(func() {
							v.openToolFileInSidecarAtLine(valStr, startLine, endLine)
						})
					} else {
						ui.Text(valStr).
							Style(style.Font("monospace"), style.FontSize(11.5), style.LineHeight(1.45), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0)).Selectable()
					}
				})
		}
	})
}

func (v *View) renderTimelineStepPlainBox(p theme.Palette, stepKey, fullOut string) {
	outExpanded := v.expandedStepOutputs[stepKey]
	displayOut, totalLines, truncated := truncateToolOutput(fullOut, outExpanded)

	ui.Column().
		Style(style.Width(style.Percent(100)), style.Padding(8, 10), style.Gap(6), style.Radius(7), style.Background(p.CodeBg), style.BorderWidth(1), style.BorderColor(p.CodeBorder)).
		Children(func() {
			if displayOut != "" {
				ui.Text(displayOut).
					Style(style.Font("monospace"), style.FontSize(11.5), style.LineHeight(1.45), style.TextColor(p.Muted)).
					Selectable()
			}
			if truncated || outExpanded {
				v.renderExpandLinesToggle(p, stepKey, outExpanded, totalLines, "行", "展开全部输出", "收起输出")
			}
		})
}

func (v *View) renderExpandLinesToggle(p theme.Palette, stateKey string, expanded bool, total int, unit, expandPrefix, collapseLabel string) {
	toggle := ui.Row().Key("step-expand-"+stateKey).
		Style(
			style.Padding(2, 6), style.Gap(4), style.Align(style.Center), style.Radius(5),
			style.Hover(style.Background(p.CardHover)),
			style.Cursor(style.CursorPointer),
		)
	toggle.Children(func() {
		lbl := fmt.Sprintf("%s (共 %d %s)", expandPrefix, total, unit)
		if expanded {
			lbl = collapseLabel
		}
		ui.Text(lbl).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(p.Blue), style.SingleLine(true))
	})
	toggle.OnClick(func() {
		v.setStepOutputFlag(stateKey, !expanded)
	})
}
