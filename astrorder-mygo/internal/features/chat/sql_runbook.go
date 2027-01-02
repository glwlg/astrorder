package chat

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const (
	runbookStatusPending   = "pending"
	runbookStatusRunning   = "running"
	runbookStatusSucceeded = "succeeded"
	runbookStatusFailed    = "failed"
	runbookStatusSkipped   = "skipped"
	runbookStatusHalted    = "halted"
)

var (
	reRunbookReadOnlyName = regexp.MustCompile(`(?i)(?:^|[_\-.])(?:verify|verification|check|checks|inspect|query|queries|select|readonly|read_only|status|diff|report|audit_query|healthcheck)(?:[_\-.]|$)`)
	reRunbookDestructName = regexp.MustCompile(`(?i)(?:^|[_\-.])(?:drop|truncate|alter|ddl|migrat\w*|schema|init|rollback|reset|cleanup|purge)(?:[_\-.]|$)|^\d{2,4}[_\-.]`)
	reRunbookGenericLabel = regexp.MustCompile(`(?i)^(?:查看|打开|查看文件|源文件|打开文件|view|open|link)$`)
	reRunbookFileURL      = regexp.MustCompile(`(?i)file://[^\s)\]>,;，；）】]+`)
)

type sqlRunbookStep struct {
	RunKey        string
	DedupKey      string
	PersistKey    string
	Order         int
	Kind          string // "file" | "snippet"
	Label         string
	Subtitle      string
	SourcePath    string
	DisplayPath   string
	Line          int
	SQL           string
	HasClass      bool
	Class         api.DBXSQLClassification
	RiskHint      string // "read_only" | "write" | "destructive" | "unknown"
	RiskEstimated bool
}

type loadedRunbookSQL struct {
	SQL   string
	Class api.DBXSQLClassification
}

type preparedPipelineStep struct {
	Step        sqlRunbookStep
	SQL         string
	Class       api.DBXSQLClassification
	FileMtimeMs int64
}

type sqlBatchConfirmState struct {
	Target   api.DBXProjectTarget
	Prepared []preparedPipelineStep
}

type runbookCardState struct {
	Collapsed       bool
	StepStates      map[string]*persistedRunbookStepState
	ExpandedSteps   map[string]bool
	LoadedSQL       map[string]loadedRunbookSQL
	LoadingSQL      map[string]bool
	LoadSQLErr      map[string]string
	Preparing       bool
	Running         bool
	Aborted         atomic.Bool
	ActiveRunKey    string
	LockedTarget    *api.DBXProjectTarget
	BatchConfirm    *sqlBatchConfirmState
	SentNoticeUntil time.Time
}

func newRunbookCardState() *runbookCardState {
	return &runbookCardState{
		StepStates:    make(map[string]*persistedRunbookStepState),
		ExpandedSteps: make(map[string]bool),
		LoadedSQL:     make(map[string]loadedRunbookSQL),
		LoadingSQL:    make(map[string]bool),
		LoadSQLErr:    make(map[string]string),
	}
}

func (rt *linkageRuntime) runbookFor(msgID string) *runbookCardState {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.runbooks == nil {
		rt.runbooks = make(map[string]*runbookCardState)
	}
	st := rt.runbooks[msgID]
	if st == nil {
		st = newRunbookCardState()
		rt.runbooks[msgID] = st
	}
	return st
}

func inferSQLFileRiskHint(basename string) string {
	stem := strings.TrimSuffix(basename, path.Ext(basename))
	if reRunbookReadOnlyName.MatchString(stem) {
		return "read_only"
	}
	if reRunbookDestructName.MatchString(stem) {
		return "destructive"
	}
	return "write"
}

func summarizeSQLSnippetStep(sqlText, hash string) (label, subtitle string) {
	lines := strings.Split(strings.ReplaceAll(sqlText, "\r\n", "\n"), "\n")
	var leadingComment string
	var codeLines []string
	inBlockComment := false

	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if inBlockComment {
			if strings.Contains(line, "*/") {
				inBlockComment = false
			}
			continue
		}
		if strings.HasPrefix(line, "--") {
			if leadingComment == "" {
				c := strings.TrimSpace(strings.TrimLeft(line, "-"))
				if c != "" {
					leadingComment = c
				}
			}
			continue
		}
		if strings.HasPrefix(line, "/*") {
			if leadingComment == "" {
				c := strings.TrimSpace(strings.TrimPrefix(line, "/*"))
				c = strings.TrimSpace(strings.TrimSuffix(c, "*/"))
				if c != "" {
					leadingComment = c
				}
			}
			if !strings.Contains(line, "*/") {
				inBlockComment = true
			}
			continue
		}
		codeLines = append(codeLines, line)
	}

	primary := strings.Join(strings.Fields(strings.Join(codeLines, " ")), " ")
	if primary != "" {
		return truncateRunesEllipsis(primary, 68), leadingComment
	}
	if leadingComment != "" {
		return truncateRunesEllipsis(leadingComment, 68), ""
	}
	return buildSQLSnippetFilename(sqlText, hash), ""
}

func isAbsLocalSQLPath(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(strings.ToLower(trimmed), "/api/") {
		return false
	}
	if strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, `\\`) {
		return true
	}
	return len(trimmed) >= 3 && ((trimmed[0] >= 'a' && trimmed[0] <= 'z') || (trimmed[0] >= 'A' && trimmed[0] <= 'Z')) && trimmed[1] == ':' && (trimmed[2] == '/' || trimmed[2] == '\\')
}

func matchExplicitAbsSQLPath(relPath string, candidates []string) string {
	if len(candidates) == 0 || isAbsLocalSQLPath(relPath) {
		return ""
	}
	cleanRel := strings.ReplaceAll(strings.TrimSpace(relPath), `\`, "/")
	cleanRel = strings.TrimPrefix(cleanRel, "./")
	cleanRel = strings.TrimLeft(cleanRel, "/")
	if cleanRel == "" {
		return ""
	}
	var matched []string
	seen := make(map[string]bool)
	for _, abs := range candidates {
		normAbs := normalizePathKey(abs)
		isWin := len(normAbs) >= 2 && normAbs[1] == ':'
		needle := "/" + cleanRel
		if isWin {
			needle = "/" + strings.ToLower(cleanRel)
		}
		if strings.HasSuffix(normAbs, needle) && !seen[normAbs] {
			seen[normAbs] = true
			matched = append(matched, abs)
		}
	}
	if len(matched) == 1 {
		return matched[0]
	}
	return ""
}

// ExtractSQLRunbookSteps extracts an ordered, deduplicated SQL execution checklist
// combining both linked/referenced .sql workspace files and inline fenced SQL blocks
// in exact document order (1:1 port of frontend/src/features/dbxExec/runbookExtractor.ts).
func ExtractSQLRunbookSteps(markdown, workspace string) []sqlRunbookStep {
	if strings.TrimSpace(markdown) == "" {
		return nil
	}
	normalized := strings.ReplaceAll(markdown, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")

	// Pre-index explicit absolute markdown link targets per line and globally so
	// bare/relative backtick mentions on the same line resolve to their exact absolute path.
	lineAbsPaths := make(map[int][]string)
	var allAbsPaths []string
	seenAllAbs := make(map[string]bool)
	{
		var fc byte
		fl := 0
		for i, line := range lines {
			trimmed := strings.TrimSpace(line)
			if fc == 0 {
				if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
					ch := trimmed[0]
					n := 0
					for n < len(trimmed) && trimmed[n] == ch {
						n++
					}
					if n >= 3 {
						fc, fl = ch, n
						continue
					}
				}
			} else {
				n := 0
				for n < len(trimmed) && trimmed[n] == fc {
					n++
				}
				if n >= fl && strings.TrimSpace(trimmed[n:]) == "" {
					fc, fl = 0, 0
				}
				continue
			}
			for _, m := range mdLinkInlineRe.FindAllStringSubmatch(line, -1) {
				if len(m) < 4 || m[1] == "!" {
					continue
				}
				clean, _, _ := parseLocalFileHrefWithLine(m[3])
				if clean == "" || !isAbsLocalSQLPath(clean) {
					continue
				}
				lineAbsPaths[i] = append(lineAbsPaths[i], clean)
				norm := normalizePathKey(clean)
				if !seenAllAbs[norm] {
					seenAllAbs[norm] = true
					allAbsPaths = append(allAbsPaths, clean)
				}
			}
		}
	}

	var steps []sqlRunbookStep
	seenDedup := make(map[string]bool)
	seenPersist := make(map[string]bool)

	pushFileStep := func(rawTarget, linkLabel string, lineIdx int) {
		clean, lineNum, _ := parseLocalFileHrefWithLine(rawTarget)
		if clean == "" || !IsSQLFilePath(clean) {
			return
		}
		lower := strings.ToLower(clean)
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
			return
		}

		resolved := clean
		if !isAbsLocalSQLPath(clean) {
			if abs := matchExplicitAbsSQLPath(clean, lineAbsPaths[lineIdx]); abs != "" {
				resolved = abs
			} else if abs := matchExplicitAbsSQLPath(clean, allAbsPaths); abs != "" {
				resolved = abs
			} else {
				resolved = resolveInlinePathWithWorkspace(clean, workspace)
			}
		}
		if resolved == "" || !IsSQLFilePath(resolved) {
			return
		}

		normResolved := normalizePathKey(resolved)
		dedupKey := "file:" + normResolved
		if seenDedup[dedupKey] {
			return
		}
		seenDedup[dedupKey] = true

		basename := baseNameOfPath(resolved)
		strippedLabel := strings.Trim(strings.TrimSpace(linkLabel), "`")
		labelClean := ""
		if strippedLabel != "" && !reRunbookGenericLabel.MatchString(strippedLabel) && IsSQLFilePath(strippedLabel) {
			labelClean, _, _ = parseLocalFileHrefWithLine(strippedLabel)
		}
		displayPath := clean
		if labelClean != "" && (strings.ContainsAny(labelClean, `/\`) || !strings.ContainsAny(clean, `/\`)) {
			displayPath = labelClean
		}
		if displayPath == "" {
			displayPath = resolved
		}
		// Compute concise relative display path when absolute path lives inside workspace.
		subSource := displayPath
		normWS := normalizePathKey(workspace)
		if normWS != "" && normWS != "/" && strings.HasPrefix(normResolved, strings.TrimRight(normWS, "/")+"/") {
			rel := strings.TrimPrefix(normResolved, strings.TrimRight(normWS, "/")+"/")
			if rel != "" && strings.Contains(rel, "/") {
				subSource = rel
			}
		}

		candidates := []string{
			"step:file:" + normalizePathKey(displayPath),
			"step:file:" + normalizePathKey(clean),
			"step:file:" + normResolved,
		}
		persistKey := candidates[2]
		for _, cand := range candidates {
			if !seenPersist[cand] {
				persistKey = cand
				break
			}
		}
		seenPersist[persistKey] = true

		steps = append(steps, sqlRunbookStep{
			RunKey:        "file:" + normResolved,
			DedupKey:      dedupKey,
			PersistKey:    persistKey,
			Order:         len(steps) + 1,
			Kind:          "file",
			Label:         basename,
			Subtitle:      parentDirHint(subSource, basename),
			SourcePath:    resolved,
			DisplayPath:   displayPath,
			Line:          lineNum,
			RiskHint:      inferSQLFileRiskHint(basename),
			RiskEstimated: true,
		})
	}

	pushSnippetStep := func(rawSQL string) {
		normSQL := strings.TrimSpace(strings.ReplaceAll(rawSQL, "\r\n", "\n"))
		if normSQL == "" {
			return
		}
		hash := shortHashHex(normSQL)
		dedupKey := "snippet:" + hash
		if seenDedup[dedupKey] {
			return
		}
		seenDedup[dedupKey] = true

		cls := ClassifySQL(normSQL)
		label, subtitle := summarizeSQLSnippetStep(normSQL, hash)
		riskHint := cls.RiskLevel
		if cls.ReadOnlyAllowed {
			riskHint = "read_only"
		}
		steps = append(steps, sqlRunbookStep{
			RunKey:        dedupKey,
			DedupKey:      dedupKey,
			PersistKey:    dedupKey,
			Order:         len(steps) + 1,
			Kind:          "snippet",
			Label:         label,
			Subtitle:      subtitle,
			SQL:           normSQL,
			HasClass:      true,
			Class:         cls,
			RiskHint:      riskHint,
			RiskEstimated: false,
		})
	}

	var fenceChar byte
	fenceLen := 0
	fenceLang := ""
	var fenceBody []string

	for lineIdx, line := range lines {
		trimmed := strings.TrimSpace(line)
		if fenceChar != 0 {
			n := 0
			for n < len(trimmed) && trimmed[n] == fenceChar {
				n++
			}
			if n >= fenceLen && strings.TrimSpace(trimmed[n:]) == "" {
				if IsSQLLanguage(fenceLang) {
					pushSnippetStep(strings.Join(fenceBody, "\n"))
				}
				fenceChar = 0
				fenceLen = 0
				fenceLang = ""
				fenceBody = nil
			} else {
				fenceBody = append(fenceBody, line)
			}
			continue
		}

		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			ch := trimmed[0]
			n := 0
			for n < len(trimmed) && trimmed[n] == ch {
				n++
			}
			if n >= 3 {
				fenceChar = ch
				fenceLen = n
				rest := strings.TrimSpace(trimmed[n:])
				if sp := strings.IndexAny(rest, " \t"); sp >= 0 {
					rest = rest[:sp]
				}
				fenceLang = rest
				fenceBody = nil
				continue
			}
		}

		// Extract explicit links, inline backticks, and bare file:// URLs left-to-right.
		type tokenHit struct {
			pos    int
			target string
			label  string
		}
		var hits []tokenHit
		for _, loc := range mdLinkInlineRe.FindAllStringSubmatchIndex(line, -1) {
			if len(loc) < 8 {
				continue
			}
			if loc[2] >= 0 && loc[3] > loc[2] && line[loc[2]:loc[3]] == "!" {
				continue
			}
			lbl := ""
			if loc[4] >= 0 && loc[5] >= loc[4] {
				lbl = line[loc[4]:loc[5]]
			}
			tgt := line[loc[6]:loc[7]]
			hits = append(hits, tokenHit{pos: loc[0], target: tgt, label: lbl})
		}
		for _, loc := range inlineCodeTickRe.FindAllStringIndex(line, -1) {
			// Skip backticks already inside a markdown link `[`a.sql`](...)`
			insideLink := false
			for _, h := range hits {
				if loc[0] > h.pos && loc[0] < h.pos+len(h.label)+4 {
					insideLink = true
					break
				}
			}
			if insideLink {
				continue
			}
			inner := strings.Trim(line[loc[0]:loc[1]], "`")
			if looksLikeInlineCodeFileRef(inner) && IsSQLFilePath(inner) {
				hits = append(hits, tokenHit{pos: loc[0], target: inner, label: inner})
			}
		}
		for _, loc := range reRunbookFileURL.FindAllStringIndex(line, -1) {
			rawURL := line[loc[0]:loc[1]]
			hits = append(hits, tokenHit{pos: loc[0], target: rawURL})
		}

		// Sort left-to-right by column offset on this line.
		for i := 1; i < len(hits); i++ {
			for j := i; j > 0 && hits[j].pos < hits[j-1].pos; j-- {
				hits[j], hits[j-1] = hits[j-1], hits[j]
			}
		}
		for _, h := range hits {
			pushFileStep(h.target, h.label, lineIdx)
		}
	}

	if fenceChar != 0 && IsSQLLanguage(fenceLang) && len(fenceBody) > 0 {
		pushSnippetStep(strings.Join(fenceBody, "\n"))
	}

	return steps
}

type runbookStepSummaryItem struct {
	Step           sqlRunbookStep
	Status         string
	Persisted      *persistedRunbookStepState
	LiveRun        *sqlRunState
	PendingConfirm *sqlConfirmState
	IsStale        bool
	CurrentMtimeMs int64
	CanonicalKey   string
}

func formatRunbookSummaryMarkdown(items []runbookStepSummaryItem, activeTarget *api.DBXProjectTarget) string {
	targetText := ""
	for _, it := range items {
		if it.Persisted != nil && it.Persisted.TargetLabel != "" {
			targetText = it.Persisted.TargetLabel
			if it.Persisted.TargetIsProd {
				targetText += " [PROD]"
			}
			break
		}
	}
	if targetText == "" {
		for _, it := range items {
			if it.LiveRun != nil && it.LiveRun.Target.ID != "" {
				targetText = it.LiveRun.Target.FormatLabel()
				if it.LiveRun.Target.IsProd {
					targetText += " [PROD]"
				}
				break
			}
		}
	}
	if targetText == "" && activeTarget != nil {
		targetText = activeTarget.FormatLabel()
		if activeTarget.IsProd {
			targetText += " [PROD]"
		}
	}

	succeededCount, failedCount, skippedCount, haltedCount := 0, 0, 0, 0
	for _, it := range items {
		switch it.Status {
		case runbookStatusSucceeded:
			succeededCount++
		case runbookStatusFailed:
			failedCount++
		case runbookStatusSkipped:
			skippedCount++
		case runbookStatusHalted:
			haltedCount++
		}
	}

	var lines []string
	if failedCount == 0 {
		suffix := ""
		if targetText != "" {
			suffix = fmt.Sprintf("（目标库：`%s`）", targetText)
		}
		lines = append(lines, fmt.Sprintf("已完成以下 %d 项 SQL 执行%s：", succeededCount, suffix))
	} else {
		tPart := ""
		if targetText != "" {
			tPart = fmt.Sprintf("目标库：`%s`，", targetText)
		}
		lines = append(lines, fmt.Sprintf("SQL 交付清单执行汇报（%s已通过 %d/%d，失败 %d）：", tPart, succeededCount, len(items), failedCount))
	}

	for _, it := range items {
		if failedCount == 0 && it.Status == runbookStatusPending && succeededCount > 0 && haltedCount == 0 && skippedCount == 0 {
			continue
		}
		lbl := "`" + it.Step.Label + "`"
		if it.Step.Kind == "file" && it.Step.Subtitle != "" {
			lbl = "`" + it.Step.Subtitle + "/" + it.Step.Label + "`"
		}
		switch it.Status {
		case runbookStatusSucceeded:
			detail := "执行通过"
			if it.Persisted != nil {
				if it.Persisted.Manual {
					detail = "已手动确认完成"
				} else if it.Persisted.SummaryText != "" {
					detail = it.Persisted.SummaryText
				}
			}
			lines = append(lines, fmt.Sprintf("%d. ✓ %s — %s", it.Step.Order, lbl, detail))
		case runbookStatusFailed:
			errMsg := "执行失败"
			if it.Persisted != nil && it.Persisted.Error != "" {
				errMsg = it.Persisted.Error
			} else if it.LiveRun != nil && it.LiveRun.Err != "" {
				errMsg = it.LiveRun.Err
			}
			lines = append(lines, fmt.Sprintf("%d. ✗ %s — 失败：%s", it.Step.Order, lbl, truncateRunesEllipsis(strings.Join(strings.Fields(errMsg), " "), 120)))
		case runbookStatusSkipped:
			lines = append(lines, fmt.Sprintf("%d. ⊘ %s — 已跳过", it.Step.Order, lbl))
		case runbookStatusHalted:
			lines = append(lines, fmt.Sprintf("%d. ⏸ %s — 未执行（前置步骤失败已中止）", it.Step.Order, lbl))
		case runbookStatusRunning:
			lines = append(lines, fmt.Sprintf("%d. ⋯ %s — 执行中", it.Step.Order, lbl))
		default:
			lines = append(lines, fmt.Sprintf("%d. ○ %s — 待执行", it.Step.Order, lbl))
		}
	}
	return strings.Join(lines, "\n")
}

func (v *View) probeSQLRunbookMtimes(rt *linkageRuntime, snap viewSnapshot, scopeKey string, steps []sqlRunbookStep) {
	if v.client == nil || (strings.TrimSpace(snap.Session.Workspace) == "" && strings.TrimSpace(snap.Session.ID) == "") {
		return
	}
	var paths []string
	pathToCanonical := make(map[string]string)
	for _, st := range steps {
		if st.Kind != "file" || strings.TrimSpace(st.SourcePath) == "" {
			continue
		}
		ck := resolveCanonicalSQLFileKey(st.SourcePath, st.DisplayPath, snap.Session.Workspace)
		if ck == "" {
			continue
		}
		if _, dup := pathToCanonical[st.SourcePath]; dup {
			continue
		}
		pathToCanonical[st.SourcePath] = ck
		paths = append(paths, st.SourcePath)
	}
	if len(paths) == 0 {
		return
	}
	probeKey := scopeKey + "|" + snap.Session.ID + "|" + strings.Join(paths, "\x00")
	rt.mu.Lock()
	if rt.probedMtimeKeys == nil {
		rt.probedMtimeKeys = make(map[string]bool)
	}
	if rt.probedMtimeKeys[probeKey] {
		rt.mu.Unlock()
		return
	}
	rt.probedMtimeKeys[probeKey] = true
	rt.mu.Unlock()

	ws := snap.Session.Workspace
	connID := snap.Session.ConnectionID
	sessID := snap.Session.ID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		res, err := v.client.CheckWorkspaceFiles(ctx, ws, paths, connID, sessID, true)
		if err != nil || len(res.Mtimes) == 0 {
			return
		}
		mapped := make(map[string]int64, len(res.Mtimes))
		for rawPath, ck := range pathToCanonical {
			if mt := res.Mtimes[rawPath]; mt > 0 {
				mapped[ck] = mt
			}
		}
		if globalSQLFileStatus.setObservedMtimes(scopeKey, mapped) {
			v.linkagesRev.Notify()
		}
	}()
}

func (v *View) persistSQLFileRunOutcome(snap viewSnapshot, target api.DBXProjectTarget, sourcePath, displayPath string, res *api.DBXExecResult, errText string, fileMtimeMs int64) {
	id := ResolveProjectDBXIdentity(snap.Session, snap.Project, snap.HasProject, snap.Agents)
	scopeKey := resolveSQLFileScopeKey(id, snap.Session)
	canonicalKey := resolveCanonicalSQLFileKey(sourcePath, displayPath, snap.Session.Workspace)
	if canonicalKey == "" {
		return
	}
	summary, elapsedMs, rowCount, hasRows, aff, stmtCount, finalErr := summarizeSQLRunResult(res, errText)
	status := runbookStatusSucceeded
	if finalErr != "" {
		status = runbookStatusFailed
	}
	riskLevel := ""
	if res != nil && res.Classification.RiskLevel != "" {
		riskLevel = res.Classification.RiskLevel
	}
	if fileMtimeMs <= 0 {
		fileMtimeMs = globalSQLFileStatus.getObservedMtime(scopeKey, canonicalKey)
	}
	globalSQLFileStatus.setEntry(scopeKey, target.ID, canonicalKey, sqlFileStatusRecord{
		persistedRunbookStepState: persistedRunbookStepState{
			Status:         status,
			SummaryText:    summary,
			Error:          finalErr,
			ElapsedMs:      elapsedMs,
			RowCount:       rowCount,
			HasRowCount:    hasRows,
			AffectedRows:   aff,
			StatementCount: stmtCount,
			TargetLabel:    target.FormatLabel(),
			TargetIsProd:   target.IsProd,
			CompletedAt:    time.Now().UnixMilli(),
			RiskLevel:      riskLevel,
		},
		SourcePath:  sourcePath,
		FileMtimeMs: fileMtimeMs,
	})
}

func (v *View) findLiveRunForRunbookStep(rt *linkageRuntime, step sqlRunbookStep, targetID string) *sqlRunState {
	matchesTarget := func(r *sqlRunState) bool {
		return r.Running || targetID == "" || targetID == "__unbound__" || r.Target.ID == targetID
	}
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	if r := rt.dbxRuns[step.RunKey]; r != nil && matchesTarget(r) {
		cp := *r
		return &cp
	}
	if step.Kind == "file" && step.SourcePath != "" {
		want := "file:" + normalizePathKey(step.SourcePath)
		for k, r := range rt.dbxRuns {
			if r != nil && strings.HasPrefix(k, "file:") && "file:"+normalizePathKey(k[5:]) == want && matchesTarget(r) {
				cp := *r
				return &cp
			}
		}
	}
	return nil
}

func (v *View) startSQLRunbookPipeline(rt *linkageRuntime, snap viewSnapshot, rb *runbookCardState, msgID, cardKey, scopeKey string, activeTarget *api.DBXProjectTarget, runnable []sqlRunbookStep) {
	if len(runnable) == 0 {
		return
	}
	if activeTarget == nil {
		v.ensureDBXHydrated(rt, true)
		rt.mu.Lock()
		rt.dbxSelectorOpenKey = cardKey
		rt.mu.Unlock()
		v.store.PushToast("请先为当前项目关联目标数据库，完成后即可按序串行执行 SQL 清单", state.ToastWarning, 2800*time.Millisecond)
		v.linkagesRev.Bump()
		return
	}
	if v.client == nil {
		v.store.PushToast("离线模式下无法串行执行 SQL 清单", state.ToastWarning, 2500*time.Millisecond)
		v.linkagesRev.Bump()
		return
	}

	targetCopy := *activeTarget
	rt.mu.Lock()
	if rb.Preparing || rb.Running {
		rt.mu.Unlock()
		return
	}
	rb.Preparing = true
	rb.LockedTarget = &targetCopy
	rb.BatchConfirm = nil
	rt.mu.Unlock()
	v.linkagesRev.Bump()

	go func() {
		// Refresh fresh disk mtimes before preflight so executed records capture current mtimes accurately.
		var filePaths []string
		filePathToCK := make(map[string]string)
		for _, step := range runnable {
			if step.Kind == "file" && step.SourcePath != "" {
				ck := resolveCanonicalSQLFileKey(step.SourcePath, step.DisplayPath, snap.Session.Workspace)
				if ck != "" {
					if _, seen := filePathToCK[step.SourcePath]; !seen {
						filePathToCK[step.SourcePath] = ck
						filePaths = append(filePaths, step.SourcePath)
					}
				}
			}
		}
		if len(filePaths) > 0 {
			mCtx, mCancel := context.WithTimeout(context.Background(), 4*time.Second)
			if mRes, mErr := v.client.CheckWorkspaceFiles(mCtx, snap.Session.Workspace, filePaths, snap.Session.ConnectionID, snap.Session.ID, true); mErr == nil && len(mRes.Mtimes) > 0 {
				mapped := make(map[string]int64, len(mRes.Mtimes))
				for rawP, ck := range filePathToCK {
					if mt := mRes.Mtimes[rawP]; mt > 0 {
						mapped[ck] = mt
					}
				}
				globalSQLFileStatus.setObservedMtimes(scopeKey, mapped)
			}
			mCancel()
		}

		prepared := make([]preparedPipelineStep, 0, len(runnable))
		newlyLoaded := make(map[string]loadedRunbookSQL, len(runnable))

		failPreflight := func(i int, step sqlRunbookStep, errMsg string) {
			failedAt := time.Now().UnixMilli()
			if step.Kind == "file" {
				ck := resolveCanonicalSQLFileKey(step.SourcePath, step.DisplayPath, snap.Session.Workspace)
				if ck != "" {
					globalSQLFileStatus.setEntry(scopeKey, targetCopy.ID, ck, sqlFileStatusRecord{
						persistedRunbookStepState: persistedRunbookStepState{
							Status:       runbookStatusFailed,
							SummaryText:  errMsg,
							Error:        errMsg,
							TargetLabel:  targetCopy.FormatLabel(),
							TargetIsProd: targetCopy.IsProd,
							CompletedAt:  failedAt,
						},
						SourcePath: step.SourcePath,
					})
				}
			}
			rt.mu.Lock()
			rb.Preparing = false
			rb.LockedTarget = nil
			if step.Kind == "file" {
				delete(rb.StepStates, step.PersistKey)
			} else {
				rb.StepStates[step.PersistKey] = &persistedRunbookStepState{
					Status:       runbookStatusFailed,
					SummaryText:  errMsg,
					Error:        errMsg,
					TargetLabel:  targetCopy.FormatLabel(),
					TargetIsProd: targetCopy.IsProd,
					CompletedAt:  failedAt,
				}
			}
			for j := i + 1; j < len(runnable); j++ {
				rb.StepStates[runnable[j].PersistKey] = &persistedRunbookStepState{
					Status:      runbookStatusHalted,
					SummaryText: "未执行",
					CompletedAt: failedAt,
				}
			}
			rb.ExpandedSteps[step.PersistKey] = true
			rt.mu.Unlock()
			v.store.PushToast(errMsg, state.ToastError, 3200*time.Millisecond)
			v.linkagesRev.Notify()
		}

		for i, step := range runnable {
			var sqlText string
			var mtimeMs int64
			if step.Kind == "snippet" {
				sqlText = strings.TrimSpace(strings.ReplaceAll(step.SQL, "\r\n", "\n"))
			} else if step.SourcePath != "" {
				rCtx, rCancel := context.WithTimeout(context.Background(), 10*time.Second)
				raw, err := v.client.ReadFile(rCtx, step.SourcePath, snap.Session.ID, snap.Session.ConnectionID)
				rCancel()
				if err != nil {
					failPreflight(i, step, fmt.Sprintf("读取 %s 失败：%v", step.Label, err))
					return
				}
				sqlText = strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
				ck := resolveCanonicalSQLFileKey(step.SourcePath, step.DisplayPath, snap.Session.Workspace)
				mtimeMs = globalSQLFileStatus.getObservedMtime(scopeKey, ck)
			}
			if sqlText == "" {
				failPreflight(i, step, step.Label+" 内容为空")
				return
			}
			cls := ClassifySQL(sqlText)
			newlyLoaded[step.RunKey] = loadedRunbookSQL{SQL: sqlText, Class: cls}
			prepared = append(prepared, preparedPipelineStep{
				Step:        step,
				SQL:         sqlText,
				Class:       cls,
				FileMtimeMs: mtimeMs,
			})
		}

		hasWriteOrDDL := false
		for _, pItem := range prepared {
			if !pItem.Class.ReadOnlyAllowed {
				hasWriteOrDDL = true
				break
			}
		}

		rt.mu.Lock()
		for k, val := range newlyLoaded {
			rb.LoadedSQL[k] = val
		}
		rb.Preparing = false
		if targetCopy.IsProd || hasWriteOrDDL {
			rb.LockedTarget = nil
			rb.BatchConfirm = &sqlBatchConfirmState{
				Target:   targetCopy,
				Prepared: prepared,
			}
			rt.activeBatchModal = newActiveSQLBatchModal(msgID, scopeKey, rb, snap, targetCopy, prepared)
			rt.mu.Unlock()
			v.linkagesRev.Notify()
			return
		}
		rt.mu.Unlock()

		v.executeSQLRunbookPipeline(rt, snap, rb, msgID, scopeKey, targetCopy, prepared, false)
	}()
}

func (v *View) executeSQLRunbookPipeline(rt *linkageRuntime, snap viewSnapshot, rb *runbookCardState, msgID, scopeKey string, target api.DBXProjectTarget, prepared []preparedPipelineStep, confirmed bool) {
	if len(prepared) == 0 || v.client == nil {
		return
	}
	id := ResolveProjectDBXIdentity(snap.Session, snap.Project, snap.HasProject, snap.Agents)
	targetCopy := target

	rb.Aborted.Store(false)
	rt.mu.Lock()
	rb.Running = true
	rb.LockedTarget = &targetCopy
	rb.BatchConfirm = nil
	rt.mu.Unlock()
	v.linkagesRev.Notify()

	defer func() {
		rt.mu.Lock()
		rb.ActiveRunKey = ""
		rb.Running = false
		rb.LockedTarget = nil
		rt.mu.Unlock()
		v.linkagesRev.Notify()
	}()

	for i, item := range prepared {
		if rb.Aborted.Load() {
			haltedAt := time.Now().UnixMilli()
			rt.mu.Lock()
			for j := i; j < len(prepared); j++ {
				rb.StepStates[prepared[j].Step.PersistKey] = &persistedRunbookStepState{
					Status:      runbookStatusHalted,
					SummaryText: "未执行",
					CompletedAt: haltedAt,
				}
			}
			rt.mu.Unlock()
			break
		}

		queryID := fmt.Sprintf("mygo_rb_%d_%d", time.Now().UnixMilli(), dbxQuerySeq.Add(1))
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(dbxDefaultTimeoutSec+5)*time.Second)

		runState := &sqlRunState{
			ID:          item.Step.RunKey,
			QueryID:     queryID,
			SourceKind:  item.Step.Kind,
			SourceLabel: item.Step.Label,
			SourcePath:  item.Step.SourcePath,
			SQL:         item.SQL,
			Target:      targetCopy,
			Running:     true,
			StartedAt:   time.Now(),
			CancelFn:    cancel,
		}
		rt.mu.Lock()
		rb.ActiveRunKey = item.Step.RunKey
		delete(rt.dbxPendingConfirm, item.Step.RunKey)
		rt.dbxRuns[item.Step.RunKey] = runState
		rt.mu.Unlock()
		v.linkagesRev.Notify()

		req := api.DBXExecRequest{
			ConnectionID: targetCopy.ConnectionID,
			Database:     targetCopy.Database,
			Schema:       targetCopy.Schema,
			SQL:          item.SQL,
			SourceKind:   item.Step.Kind,
			SourceName:   item.Step.Label,
			ProjectKey:   id.ProjectKey,
			WorkspaceKey: id.WorkspaceKey,
			SessionID:    snap.Session.ID,
			Confirmed:    confirmed,
			MaxRows:      dbxDefaultMaxRows,
			TimeoutSecs:  dbxDefaultTimeoutSec,
			QueryID:      queryID,
		}
		res, err := v.client.ExecuteDBXSQL(ctx, req)
		cancel()

		if err != nil {
			var confirmErr *api.DBXConfirmRequiredError
			if errors.As(err, &confirmErr) {
				prodTarget := targetCopy
				if confirmErr.IsProd {
					prodTarget.IsProd = true
				}
				rt.mu.Lock()
				delete(rt.dbxRuns, item.Step.RunKey)
				rb.BatchConfirm = &sqlBatchConfirmState{
					Target:   prodTarget,
					Prepared: prepared[i:],
				}
				rt.activeBatchModal = newActiveSQLBatchModal(msgID, scopeKey, rb, snap, prodTarget, prepared[i:])
				rt.mu.Unlock()
				return
			}
		}

		cancelled := errors.Is(err, context.Canceled) || rb.Aborted.Load()
		var resPtr *api.DBXExecResult
		var errText string
		if err != nil {
			if cancelled {
				errText = "已取消执行"
			} else {
				errText = err.Error()
			}
		} else {
			resCopy := res
			resPtr = &resCopy
			if !resCopy.OK && resCopy.Error != "" {
				errText = resCopy.Error
			}
		}
		summary, elapsedMs, rowCount, hasRows, aff, stmtCount, finalErr := summarizeSQLRunResult(resPtr, errText)

		rt.mu.Lock()
		if cur := rt.dbxRuns[item.Step.RunKey]; cur != nil && cur.QueryID == queryID {
			cur.Running = false
			cur.CancelFn = nil
			cur.Result = resPtr
			cur.Err = finalErr
		}
		rt.mu.Unlock()

		if finalErr == "" {
			if item.Step.Kind == "file" {
				v.persistSQLFileRunOutcome(snap, targetCopy, item.Step.SourcePath, item.Step.DisplayPath, resPtr, "", item.FileMtimeMs)
				rt.mu.Lock()
				rt.dbxFileStatus[item.Step.RunKey] = "ok"
				delete(rb.StepStates, item.Step.PersistKey)
				rt.mu.Unlock()
			} else {
				rt.mu.Lock()
				rb.StepStates[item.Step.PersistKey] = &persistedRunbookStepState{
					Status:         runbookStatusSucceeded,
					SummaryText:    summary,
					ElapsedMs:      elapsedMs,
					RowCount:       rowCount,
					HasRowCount:    hasRows,
					AffectedRows:   aff,
					StatementCount: stmtCount,
					TargetLabel:    targetCopy.FormatLabel(),
					TargetIsProd:   targetCopy.IsProd,
					CompletedAt:    time.Now().UnixMilli(),
					RiskLevel:      item.Class.RiskLevel,
				}
				rt.mu.Unlock()
			}
			v.linkagesRev.Notify()
			continue
		}

		// Failure or cancellation -> mark this step failed and IMMEDIATELY halt all subsequent steps!
		failedAt := time.Now().UnixMilli()
		failedState := &persistedRunbookStepState{
			Status:         runbookStatusFailed,
			SummaryText:    finalErr,
			Error:          finalErr,
			ElapsedMs:      elapsedMs,
			StatementCount: stmtCount,
			TargetLabel:    targetCopy.FormatLabel(),
			TargetIsProd:   targetCopy.IsProd,
			CompletedAt:    failedAt,
			RiskLevel:      item.Class.RiskLevel,
		}
		if item.Step.Kind == "file" && !cancelled {
			v.persistSQLFileRunOutcome(snap, targetCopy, item.Step.SourcePath, item.Step.DisplayPath, resPtr, finalErr, item.FileMtimeMs)
		}
		rt.mu.Lock()
		if item.Step.Kind == "file" && !cancelled {
			rt.dbxFileStatus[item.Step.RunKey] = "err"
			delete(rb.StepStates, item.Step.PersistKey)
		} else {
			rb.StepStates[item.Step.PersistKey] = failedState
		}
		for j := i + 1; j < len(prepared); j++ {
			rb.StepStates[prepared[j].Step.PersistKey] = &persistedRunbookStepState{
				Status:      runbookStatusHalted,
				SummaryText: "未执行",
				CompletedAt: failedAt,
			}
		}
		rb.ExpandedSteps[item.Step.PersistKey] = true
		rt.mu.Unlock()
		v.linkagesRev.Notify()
		break
	}
}

func (v *View) stopSQLRunbookPipeline(rt *linkageRuntime, rb *runbookCardState) {
	rb.Aborted.Store(true)
	rt.mu.RLock()
	activeKey := rb.ActiveRunKey
	rt.mu.RUnlock()
	if activeKey != "" {
		v.cancelDBXSQLRun(rt, activeKey)
	}
	v.linkagesRev.Bump()
}

func (v *View) renderSQLRunbookCard(p theme.Palette, rt *linkageRuntime, snap viewSnapshot, msgID string, steps []sqlRunbookStep) {
	if len(steps) == 0 {
		return
	}
	rb := rt.runbookFor(msgID)
	id := ResolveProjectDBXIdentity(snap.Session, snap.Project, snap.HasProject, snap.Agents)
	scopeKey := resolveSQLFileScopeKey(id, snap.Session)

	// Probe fresh disk mtimes asynchronously so modified SQL files flip to "已更新".
	v.probeSQLRunbookMtimes(rt, snap, scopeKey, steps)

	dbxTargets, activeDBX, dbxBound := resolveDBXTargets(rt, snap)
	cardKey := "sql-runbook-" + msgID

	rt.mu.RLock()
	pickerOpen := rt.dbxSelectorOpenKey == cardKey
	collapsed := rb.Collapsed
	preparing := rb.Preparing
	pipelineRunning := rb.Running
	var lockedTarget *api.DBXProjectTarget
	if rb.LockedTarget != nil {
		cp := *rb.LockedTarget
		lockedTarget = &cp
	}
	var batchConf *sqlBatchConfirmState
	if rb.BatchConfirm != nil {
		cp := *rb.BatchConfirm
		batchConf = &cp
	}
	sentNoticeActive := !rb.SentNoticeUntil.IsZero() && time.Now().Before(rb.SentNoticeUntil)
	rt.mu.RUnlock()

	targetLocked := preparing || pipelineRunning
	displayTarget := activeDBX
	if targetLocked && lockedTarget != nil {
		displayTarget = lockedTarget
	}
	effectiveTargetID := "__unbound__"
	isProd := false
	targetLabel := "关联数据库"
	if displayTarget != nil {
		effectiveTargetID = displayTarget.ID
		isProd = displayTarget.IsProd
		targetLabel = displayTarget.FormatLabel()
	}

	// Build resolved step summaries (merging live runs + persisted file statuses + message-local snippet/skip/halt states).
	items := make([]runbookStepSummaryItem, 0, len(steps))
	succeededCount, failedCount, skippedCount, haltedCount := 0, 0, 0, 0
	anyRunning := pipelineRunning
	var runnableSteps []sqlRunbookStep

	for _, step := range steps {
		liveRun := v.findLiveRunForRunbookStep(rt, step, effectiveTargetID)
		var pendingConf *sqlConfirmState
		rt.mu.RLock()
		if cf := rt.dbxPendingConfirm[step.RunKey]; cf != nil {
			cp := *cf
			pendingConf = &cp
		}
		localState := rb.StepStates[step.PersistKey]
		loaded, hasLoaded := rb.LoadedSQL[step.RunKey]
		rt.mu.RUnlock()

		// Sync completed snippet live runs into message-local persisted state automatically.
		if step.Kind == "snippet" && liveRun != nil && !liveRun.Running {
			summary, elapsedMs, rowCount, hasRows, aff, stmtCount, finalErr := summarizeSQLRunResult(liveRun.Result, liveRun.Err)
			st := runbookStatusSucceeded
			if finalErr != "" {
				st = runbookStatusFailed
			}
			riskLvl := ClassifySQL(liveRun.SQL).RiskLevel
			if liveRun.Result != nil && liveRun.Result.Classification.RiskLevel != "" {
				riskLvl = liveRun.Result.Classification.RiskLevel
			}
			synced := &persistedRunbookStepState{
				Status:         st,
				SummaryText:    summary,
				Error:          finalErr,
				ElapsedMs:      elapsedMs,
				RowCount:       rowCount,
				HasRowCount:    hasRows,
				AffectedRows:   aff,
				StatementCount: stmtCount,
				TargetLabel:    liveRun.Target.FormatLabel(),
				TargetIsProd:   liveRun.Target.IsProd,
				CompletedAt:    liveRun.StartedAt.UnixMilli(),
				RiskLevel:      riskLvl,
			}
			if localState == nil || (localState.Status != runbookStatusSkipped && localState.CompletedAt < synced.CompletedAt) {
				rt.mu.Lock()
				rb.StepStates[step.PersistKey] = synced
				rt.mu.Unlock()
				localState = synced
			}
		}

		canonicalKey := ""
		var eval sqlFileStatusEvaluation
		if step.Kind == "file" {
			canonicalKey = resolveCanonicalSQLFileKey(step.SourcePath, step.DisplayPath, snap.Session.Workspace)
			rec, curMtime := globalSQLFileStatus.getEntry(scopeKey, effectiveTargetID, canonicalKey)
			eval = evaluateSQLFileStatus(rec, curMtime)
		}

		var persisted *persistedRunbookStepState
		if step.Kind != "file" {
			persisted = localState
		} else if eval.Effective != nil && eval.Effective.Status == runbookStatusSucceeded {
			cp := eval.Effective.persistedRunbookStepState
			persisted = &cp
		} else if eval.IsStale {
			if localState != nil && (localState.Status == runbookStatusSkipped || localState.Status == runbookStatusHalted) &&
				(eval.CurrentMtimeMs <= 0 || localState.CompletedAt >= eval.CurrentMtimeMs) {
				persisted = localState
			}
		} else if eval.Effective != nil && localState != nil {
			fTs := eval.Effective.UpdatedAt
			if fTs <= 0 {
				fTs = eval.Effective.CompletedAt
			}
			if localState.CompletedAt >= fTs {
				persisted = localState
			} else {
				cp := eval.Effective.persistedRunbookStepState
				persisted = &cp
			}
		} else if eval.Effective != nil {
			cp := eval.Effective.persistedRunbookStepState
			persisted = &cp
		} else {
			persisted = localState
		}

		status := runbookStatusPending
		if liveRun != nil && liveRun.Running {
			status = runbookStatusRunning
			anyRunning = true
		} else if persisted != nil && persisted.Status != "" {
			status = persisted.Status
		}

		switch status {
		case runbookStatusSucceeded:
			succeededCount++
		case runbookStatusFailed:
			failedCount++
		case runbookStatusSkipped:
			skippedCount++
		case runbookStatusHalted:
			haltedCount++
		}
		if status != runbookStatusSucceeded && status != runbookStatusSkipped {
			runnableSteps = append(runnableSteps, step)
		}

		// Upgrade risk classification if loaded or live-executed.
		if liveRun != nil && liveRun.Result != nil && liveRun.Result.Classification.RiskLevel != "" {
			step.Class = liveRun.Result.Classification
			step.HasClass = true
			if step.Class.ReadOnlyAllowed {
				step.RiskHint = "read_only"
			} else {
				step.RiskHint = step.Class.RiskLevel
			}
			step.RiskEstimated = false
		} else if hasLoaded {
			step.Class = loaded.Class
			step.HasClass = true
			if loaded.Class.ReadOnlyAllowed {
				step.RiskHint = "read_only"
			} else {
				step.RiskHint = loaded.Class.RiskLevel
			}
			step.RiskEstimated = false
		} else if persisted != nil && persisted.RiskLevel != "" {
			step.RiskHint = persisted.RiskLevel
			step.RiskEstimated = false
		}

		items = append(items, runbookStepSummaryItem{
			Step:           step,
			Status:         status,
			Persisted:      persisted,
			LiveRun:        liveRun,
			PendingConfirm: pendingConf,
			IsStale:        eval.IsStale,
			CurrentMtimeMs: eval.CurrentMtimeMs,
			CanonicalKey:   canonicalKey,
		})
	}

	executedOrSkippedCount := succeededCount + failedCount + skippedCount
	isMultiStep := len(steps) >= 2
	headerTitle := "关联 SQL 脚本"
	if isMultiStep {
		headerTitle = fmt.Sprintf("交付执行清单 · %d 步 SQL", len(steps))
	}

	progressBg, progressInk := p.WellBg, p.Muted
	switch {
	case failedCount > 0:
		progressBg, progressInk = p.RedSoft, p.Red
	case anyRunning:
		progressBg, progressInk = p.OrangeSoft, p.Orange
	case succeededCount == len(steps):
		progressBg, progressInk = p.EmeraldSoft, p.Emerald
	}

	ui.Column().Key(cardKey).
		Style(s.Width(s.Percent(100)), s.Radius(10), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Overflow(s.Clip)).
		Children(func() {
			// --- Header Bar (1:1 SqlRunbookCard.tsx:914-1041) ---
			headerStyle := []s.Attr{
				s.Width(s.Percent(100)),
				s.Padding(7, 10),
				s.Gap(6),
				s.Align(s.Center),
				s.Wrap(true),
				s.Background(p.CardActive),
			}
			if !collapsed {
				headerStyle = append(headerStyle, s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Border))
			}
			headerRow := ui.Row().Style(headerStyle...)
			headerRow.Children(func() {
				// Collapse toggle + title
				collapseBtn := ui.Row().Key("rb-collapse-"+msgID).
					Style(
						s.Padding(2, 4),
						s.Gap(5),
						s.Align(s.Center),
						s.Radius(6),
						s.Cursor(s.CursorPointer),
						s.NoShrink(true),
						s.Hover(s.Background(p.CardHover)),
					).
					Role(ui.RoleButton).
					Label(headerTitle)
				collapseBtn.Children(func() {
					if collapsed {
						svgIcon("chevron-right", 13, p.Muted)
					} else {
						svgIcon("chevron-down", 13, p.Muted)
					}
					svgIcon("database", 13, p.Emerald)
					ui.Text(headerTitle).Style(s.FontSize(11.5), s.FontWeight(650), s.TextColor(p.Ink), s.NoWrap(true))
				})
				collapseBtn.OnClick(func() {
					rt.mu.Lock()
					rb.Collapsed = !rb.Collapsed
					rt.mu.Unlock()
					v.linkagesRev.Bump()
				})

				// Progress pill: 已完成 X/N
				ui.Box().Style(s.Padding(2, 7), s.Radius(99), s.Background(progressBg), s.NoShrink(true)).Children(func() {
					ui.Textf("已完成 %d/%d", succeededCount, len(steps)).
						Style(s.Font("monospace"), s.FontSize(10.5), s.FontWeight(650), s.TextColor(progressInk), s.NoWrap(true))
				})

				ui.Spacer()

				// Target DB selector chip
				tBg, tBd, tInk := p.CardBg, p.Border, p.Ink
				if isProd {
					tBg, tBd, tInk = p.RedSoft, p.Red.Alpha(0.45), p.Red
				}
				tTip := "点击切换或关联目标数据库"
				if targetLocked {
					tTip = "流水线执行中，目标数据库已锁定为 " + targetLabel
				}
				tDisp := targetLabel
				if isProd {
					tDisp += " [PROD]"
				}
				tBtn := linkageChipBtn("rb-target-"+msgID, p, "database", tDisp, tTip, tBg, tBd, tInk)
				tBtn.OnClick(func() {
					if targetLocked {
						return
					}
					v.ensureDBXHydrated(rt, len(dbxTargets) == 0)
					rt.mu.Lock()
					if rt.dbxSelectorOpenKey == cardKey {
						rt.dbxSelectorOpenKey = ""
					} else {
						rt.dbxSelectorOpenKey = cardKey
					}
					rt.mu.Unlock()
					v.linkagesRev.Bump()
				})

				// Serial Pipeline Button: 按序串行执行 / 读取 SQL… / 停止流水线 / 全部已完成
				if isMultiStep {
					if pipelineRunning {
						stopBtn := linkageChipBtn("rb-stop-"+msgID, p, "stop", "停止流水线", "立即停止后续未执行步骤并取消当前查询", p.Red, p.Red, s.Hex("#FFFFFF"))
						stopBtn.OnClick(func() {
							v.stopSQLRunbookPipeline(rt, rb)
						})
					} else {
						pipeLabel := "按序串行执行"
						pipeTip := fmt.Sprintf("按顺序依次执行剩余 %d 步 SQL（遇错立即中止）", len(runnableSteps))
						pipeBg, pipeBd, pipeInk := p.Orange, p.Orange, s.Hex("#FFFFFF")
						if isProd {
							pipeBg, pipeBd = p.Red, p.Red
						}
						if preparing {
							pipeLabel = "读取 SQL…"
							pipeBg, pipeBd, pipeInk = p.OrangeSoft, p.Orange.Alpha(0.5), p.Orange
						} else if len(runnableSteps) == 0 {
							pipeLabel = "全部已完成"
							pipeTip = "所有步骤均已完成或跳过"
							pipeBg, pipeBd, pipeInk = p.EmeraldSoft, p.Emerald.Alpha(0.45), p.Emerald
						}
						pipeBtn := linkageChipBtn("rb-pipeline-"+msgID, p, "play", pipeLabel, pipeTip, pipeBg, pipeBd, pipeInk)
						pipeBtn.OnClick(func() {
							if !preparing && len(runnableSteps) > 0 {
								v.startSQLRunbookPipeline(rt, snap, rb, msgID, cardKey, scopeKey, displayTarget, runnableSteps)
							}
						})
					}
				}
			})

			if pickerOpen && !targetLocked {
				v.renderDBXTargetSelectorPanel(p, rt, snap, cardKey, dbxTargets, displayTarget, dbxBound)
			}

			// Batch confirmation renders as a centered floating Modal on ui.Overlay
			// (matching SqlBatchConfirmModal in SqlExecuteConfirmModal.tsx); suppress
			// inline duplicate while the floating modal is active.
			if batchConf != nil {
				rt.mu.RLock()
				modalActive := rt.activeBatchModal != nil
				rt.mu.RUnlock()
				if !modalActive {
					rt.mu.Lock()
					rt.activeBatchModal = newActiveSQLBatchModal(msgID, scopeKey, rb, snap, batchConf.Target, batchConf.Prepared)
					rt.mu.Unlock()
					v.linkagesRev.Notify()
				}
			}

			if collapsed {
				return
			}

			// --- Step Rows ---
			for idx := range items {
				it := items[idx]
				step := it.Step
				showStaleBadge := it.Status == runbookStatusPending && it.IsStale
				isReadOnly := step.RiskHint == "read_only"
				isDestructive := step.RiskHint == "destructive"

				rt.mu.RLock()
				isExpanded := rb.ExpandedSteps[step.PersistKey]
				loaded, hasLoaded := rb.LoadedSQL[step.RunKey]
				loadingSQL := rb.LoadingSQL[step.RunKey]
				loadSQLErr := rb.LoadSQLErr[step.RunKey]
				rt.mu.RUnlock()

				previewSQL := ""
				if it.LiveRun != nil && it.LiveRun.SQL != "" {
					previewSQL = it.LiveRun.SQL
				} else if hasLoaded && loaded.SQL != "" {
					previewSQL = loaded.SQL
				} else if step.SQL != "" {
					previewSQL = step.SQL
				}
				canExpand := true

				rowBg := s.Color{}
				switch {
				case it.Status == runbookStatusRunning:
					rowBg = p.OrangeSoft.Alpha(0.35)
				case it.Status == runbookStatusFailed:
					rowBg = p.RedSoft.Alpha(0.28)
				case showStaleBadge:
					rowBg = p.AmberSoft.Alpha(0.28)
				}

				ui.Column().Key(fmt.Sprintf("rb-step-%s-%d", msgID, idx)).Style(s.Width(s.Percent(100))).Children(func() {
					rowStyle := []s.Attr{
						s.Width(s.Percent(100)),
						s.Padding(6, 10),
						s.Gap(6),
						s.Align(s.Center),
						s.BorderColor(p.Border.Alpha(0.5)),
						s.BorderWidth(0, 0, 1, 0),
					}
					if rowBg.IsSet() {
						rowStyle = append(rowStyle, s.Background(rowBg))
					}
					ui.Row().
						Style(rowStyle...).
						Children(func() {
							// 1. Checkbox (manual mark/unmark completed, persisted per target DB)
							checked := it.Status == runbookStatusSucceeded
							cbBg, cbBd := p.CardBg, p.BorderStrong
							if checked {
								cbBg, cbBd = p.Emerald, p.Emerald
							}
							cb := ui.Box().Key(fmt.Sprintf("rb-chk-%s-%d", msgID, idx)).
								Style(s.Width(16), s.Height(16), s.Radius(4), s.Background(cbBg), s.BorderWidth(1), s.BorderColor(cbBd), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).Role(ui.RoleCheckBox).
								Label(fmt.Sprintf("标记步骤 %d %s 为已完成", step.Order, step.Label)).
								Tooltip("勾选/取消标记为已完成（按当前目标库持久保存）")

							cb.Children(func() {
								if checked {
									svgIcon("check", 11, s.Hex("#FFFFFF"))
								}
							})
							cb.OnClick(func() {
								if it.Status == runbookStatusRunning || pipelineRunning {
									return
								}
								if step.Kind == "file" {
									if checked {
										globalSQLFileStatus.clearEntry(scopeKey, effectiveTargetID, it.CanonicalKey)
									} else if it.CanonicalKey != "" {
										sumTxt := "手动勾选已完成"
										manual := true
										if it.Persisted != nil && it.Persisted.Status == runbookStatusSucceeded && it.Persisted.SummaryText != "" {
											sumTxt = it.Persisted.SummaryText
											manual = it.Persisted.ElapsedMs == 0
										}
										globalSQLFileStatus.setEntry(scopeKey, effectiveTargetID, it.CanonicalKey, sqlFileStatusRecord{
											persistedRunbookStepState: persistedRunbookStepState{
												Status:       runbookStatusSucceeded,
												SummaryText:  sumTxt,
												TargetLabel:  targetLabel,
												TargetIsProd: isProd,
												Manual:       manual,
												CompletedAt:  time.Now().UnixMilli(),
											},
											SourcePath:  step.SourcePath,
											FileMtimeMs: it.CurrentMtimeMs,
										})
									}
									rt.mu.Lock()
									delete(rb.StepStates, step.PersistKey)
									rt.mu.Unlock()
								} else {
									rt.mu.Lock()
									if checked {
										delete(rb.StepStates, step.PersistKey)
									} else {
										rb.StepStates[step.PersistKey] = &persistedRunbookStepState{
											Status:       runbookStatusSucceeded,
											SummaryText:  "手动勾选已完成",
											TargetLabel:  targetLabel,
											TargetIsProd: isProd,
											Manual:       true,
											CompletedAt:  time.Now().UnixMilli(),
										}
									}
									rt.mu.Unlock()
								}
								v.linkagesRev.Bump()
							})

							// 2. Step order number
							ui.Textf("%d.", step.Order).
								Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(700), s.TextColor(p.Muted), s.NoWrap(true), s.NoShrink(true))

							// 3. Status badge (已更新 / 待执行 / 执行中 / 已通过 / 失败 / 已跳过 / 未执行)
							stLbl, stBg, stInk, stTip := "待执行", p.WellBg, p.Muted, ""
							switch {
							case showStaleBadge:
								stLbl, stBg, stInk = "已更新", p.AmberSoft, p.Amber
								mtLbl := formatSQLFileMtimeLabel(it.CurrentMtimeMs)
								if mtLbl != "" {
									stTip = fmt.Sprintf("SQL 文件已更新（%s），与上次执行版本不同，需重新执行", mtLbl)
								} else {
									stTip = "SQL 文件已更新，与上次执行版本不同，需重新执行"
								}
							case it.Status == runbookStatusRunning:
								stLbl, stBg, stInk = "执行中", p.OrangeSoft, p.Orange
							case it.Status == runbookStatusSucceeded:
								stLbl, stBg, stInk = "已通过", p.EmeraldSoft, p.Emerald
							case it.Status == runbookStatusFailed:
								stLbl, stBg, stInk = "失败", p.RedSoft, p.Red
							case it.Status == runbookStatusSkipped:
								stLbl, stBg, stInk = "已跳过", p.WellBg, p.Subtle
							case it.Status == runbookStatusHalted:
								stLbl, stBg, stInk = "未执行", p.AmberSoft, p.Amber
							}
							badgeBox := ui.Row().Style(s.Padding(2, 6), s.Gap(3), s.Align(s.Center), s.Radius(99), s.Background(stBg), s.NoShrink(true))
							if stTip != "" {
								badgeBox.Tooltip(stTip)
							}
							badgeBox.Children(func() {
								if it.Status == runbookStatusRunning {
									theme.LiveSpinner(p, 9)
								} else if it.Status == runbookStatusSucceeded {
									svgIcon("check", 10, stInk)
								} else if it.Status == runbookStatusFailed {
									svgIcon("alert-triangle", 10, stInk)
								} else if showStaleBadge {
									svgIcon("refresh", 10, stInk)
								}
								ui.Text(stLbl).Style(s.FontSize(10), s.FontWeight(650), s.TextColor(stInk), s.NoWrap(true))
							})

							// 4. Label + parent directory / comment subtitle (solves duplicate record-applied.sql ambiguity!)
							fullTip := step.Label
							if step.Kind == "file" && step.SourcePath != "" {
								fullTip = step.SourcePath
							} else if step.SQL != "" {
								fullTip = step.SQL
							}
							mainCol := ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(6), s.Align(s.Center)).Tooltip(fullTip)
							mainCol.Children(func() {
								if step.Kind == "file" {
									svgIcon("files", 12, p.Muted)
								} else {
									svgIcon("code", 12, p.Muted)
								}
								lblInk := p.Ink
								if it.Status == runbookStatusSkipped {
									lblInk = p.Subtle
								}
								ui.Text(step.Label).Style(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(600), s.TextColor(lblInk), s.SingleLine(true), s.Ellipsis("…"), s.NoShrink(true))
								if step.Subtitle != "" {
									ui.Text(step.Subtitle).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(p.Subtle), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
								}
							})

							// 5. Safety risk badge (只读 / 写/DDL)
							riskLbl, riskBg, riskInk := "写/DDL", p.AmberSoft, p.Amber
							if isReadOnly {
								riskLbl, riskBg, riskInk = "只读", p.EmeraldSoft, p.Emerald
							} else if isDestructive {
								riskBg, riskInk = p.RedSoft, p.Red
							}
							riskTip := "包含写入、事务或 DDL 语句，执行前需确认"
							if step.RiskEstimated {
								riskTip = "基于文件名预估，执行前将读取完整 SQL 进行安全校验"
							} else if isReadOnly {
								riskTip = "纯只读 SQL"
							}
							ui.Box().Style(s.Padding(2, 6), s.Radius(5), s.Background(riskBg), s.NoShrink(true)).Tooltip(riskTip).Children(func() {
								ui.Text(riskLbl).Style(s.FontSize(10), s.FontWeight(650), s.TextColor(riskInk), s.NoWrap(true))
							})

							// 6. Compact execution metric pill
							if it.Persisted != nil && it.Persisted.SummaryText != "" &&
								it.Status != runbookStatusPending && it.Status != runbookStatusRunning &&
								it.Status != runbookStatusHalted && it.Status != runbookStatusSkipped {
								mTxt := it.Persisted.SummaryText
								mInk := p.Muted
								if it.Status == runbookStatusFailed {
									if it.Persisted.Error != "" {
										mTxt = it.Persisted.Error
									}
									mInk = p.Red
								}
								ui.Text(truncateRunesEllipsis(strings.Join(strings.Fields(mTxt), " "), 32)).
									Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(mInk), s.SingleLine(true), s.NoShrink(true)).Tooltip(mTxt)
							}

							// 7. Row Actions: 跳过/恢复 | 详情 | 执行/重跑/取消 | DBX | 源码
							if isMultiStep && it.Status != runbookStatusRunning && it.Status != runbookStatusSucceeded {
								skipLbl := "跳过"
								skipTip := "跳过此步骤（串行执行将自动跳过）"
								if it.Status == runbookStatusSkipped {
									skipLbl = "恢复"
									skipTip = "恢复到待执行队列"
								}
								skipBtn := linkageChipBtn(fmt.Sprintf("rb-skip-%s-%d", msgID, idx), p, "", skipLbl, skipTip, p.CardBg, p.Border, p.Muted)
								skipBtn.OnClick(func() {
									if pipelineRunning {
										return
									}
									rt.mu.Lock()
									if it.Status == runbookStatusSkipped {
										delete(rb.StepStates, step.PersistKey)
									} else {
										rb.StepStates[step.PersistKey] = &persistedRunbookStepState{
											Status:      runbookStatusSkipped,
											SummaryText: "已跳过",
											CompletedAt: time.Now().UnixMilli(),
										}
									}
									rt.mu.Unlock()
									v.linkagesRev.Bump()
								})
							}

							if canExpand {
								detBg, detBd, detInk := p.CardBg, p.Border, p.Muted
								if isExpanded {
									detBg, detBd, detInk = p.OrangeSoft, p.Orange.Alpha(0.45), p.Orange
								}
								detBtn := linkageChipBtn(fmt.Sprintf("rb-det-%s-%d", msgID, idx), p, "", "详情", "展开/收起 SQL 内容与执行结果", detBg, detBd, detInk)
								detBtn.OnClick(func() {
									nextExp := !isExpanded
									rt.mu.Lock()
									rb.ExpandedSteps[step.PersistKey] = nextExp
									rt.mu.Unlock()
									if nextExp && previewSQL == "" && step.Kind == "file" {
										v.loadRunbookStepSQL(rt, snap, rb, step)
									}
									v.linkagesRev.Bump()
								})
							}

							if it.Status == runbookStatusRunning {
								cancelBtn := linkageChipBtn(fmt.Sprintf("rb-cancel-%s-%d", msgID, idx), p, "stop", "取消", "取消当前步骤查询", p.RedSoft, p.Red, p.Red)
								cancelBtn.OnClick(func() {
									v.cancelDBXSQLRun(rt, step.RunKey)
								})
							} else {
								runLbl := "执行"
								if it.Status == runbookStatusSucceeded || it.Status == runbookStatusFailed {
									runLbl = "重跑"
								}
								rBg, rBd, rInk := p.OrangeSoft, p.Orange.Alpha(0.5), p.Orange
								if isProd {
									rBg, rBd, rInk = p.RedSoft, p.Red.Alpha(0.5), p.Red
								}
								runBtn := linkageChipBtn(fmt.Sprintf("rb-run-%s-%d", msgID, idx), p, "play", runLbl, fmt.Sprintf("单独执行步骤 %d：%s", step.Order, step.Label), rBg, rBd, rInk)
								runBtn.OnClick(func() {
									if pipelineRunning || preparing {
										return
									}
									if step.Kind == "file" {
										v.triggerDBXSQLFileRun(rt, snap, step.SourcePath, step.DisplayPath)
									} else if step.SQL != "" {
										v.triggerDBXSQLRun(rt, snap, step.RunKey, step.SQL, "snippet", step.Label, "", displayTarget, false)
									}
								})
							}

							dbxBtn := linkageChipBtn(fmt.Sprintf("rb-dbx-%s-%d", msgID, idx), p, "database", "DBX", "在右侧 DBX 打开并写入 SQL", p.CardBg, p.Border, p.Muted)
							dbxBtn.OnClick(func() {
								if step.Kind == "file" {
									v.openSQLFileInDBX(snap, step.SourcePath, step.Label)
								} else if step.SQL != "" {
									v.openSQLInDBX(buildSQLSnippetFilename(step.SQL, shortHashHex(step.SQL)), step.SQL)
								}
							})

							if step.Kind == "file" {
								editBtn := linkageChipBtn(fmt.Sprintf("rb-edit-%s-%d", msgID, idx), p, "code", "源码", "在右侧代码编辑器打开", p.CardBg, p.Border, p.Muted)
								editBtn.OnClick(func() {
									v.openSidecarForPathAtLine(step.SourcePath, step.Line, step.Line)
								})
							}
						})

					if it.PendingConfirm != nil {
						rt.mu.RLock()
						singleActive := rt.activeSingleModal != nil && rt.activeSingleModal.RunKey == it.PendingConfirm.RunKey
						rt.mu.RUnlock()
						if !singleActive {
							v.renderSQLConfirmBanner(p, rt, snap, it.PendingConfirm)
						}
					}

					// Expanded step detail (inline result card / error box / line-numbered SQL content)
					if isExpanded || (it.LiveRun != nil && it.LiveRun.Running) {
						ui.Column().Style(s.Width(s.Percent(100)), s.Padding(6, 10), s.Gap(6), s.Background(p.WellBg.Alpha(0.45)), s.BorderColor(p.Border.Alpha(0.5)), s.BorderWidth(0, 0, 1, 0)).Children(func() {
							if it.LiveRun != nil {
								v.renderInlineSQLResultCard(p, rt, snap, it.LiveRun)
							} else if it.Persisted != nil && it.Persisted.Error != "" {
								ui.Box().Style(s.Width(s.Percent(100)), s.Padding(8, 10), s.Radius(8), s.Background(p.RedSoft), s.BorderWidth(1), s.BorderColor(p.Red.Alpha(0.4))).Children(func() {
									ui.Text(it.Persisted.Error).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(p.Red)).Selectable()
								})
							}
							if loadingSQL && previewSQL == "" {
								ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Padding(4, 2)).Children(func() {
									theme.LiveSpinner(p, 12)
									ui.Text("正在读取 "+step.Label+" 内容…").Style(s.FontSize(11.5), s.TextColor(p.Muted))
								})
							} else if loadSQLErr != "" && previewSQL == "" {
								ui.Text(loadSQLErr).Style(s.FontSize(11.5), s.TextColor(p.Red))
							} else if previewSQL != "" && it.LiveRun == nil {
								if step.HasClass && len(step.Class.Warnings) > 0 {
									ui.Box().Style(s.Width(s.Percent(100)), s.Padding(5, 9), s.Radius(6), s.Background(condModalColor(isDestructive, p.RedSoft, p.AmberSoft))).Children(func() {
										ui.Text(strings.Join(step.Class.Warnings, "；")).Style(s.FontSize(11), s.TextColor(condModalColor(isDestructive, p.Red, p.Amber)))
									})
								}
								ui.Box().Style(s.Width(s.Percent(100)), s.Radius(8), s.BorderWidth(1), s.BorderColor(p.Border), s.Overflow(s.Clip)).Children(func() {
									renderSQLCodePreview(p, fmt.Sprintf("rb-step-sql-%s-%d", msgID, idx), previewSQL, 300, 240)
								})
							}
						})
					}
				})
			}

			// --- Footer Bar (1:1 SqlRunbookCard.tsx:1268-1330) ---
			if isMultiStep || executedOrSkippedCount > 0 {
				ui.Row().
					Style(s.Width(s.Percent(100)), s.Padding(6, 10), s.Gap(8), s.Align(s.Center), s.Wrap(true), s.Background(p.CardActive)).
					Children(func() {
						hintText := "串行执行，任一步骤失败立即中止"
						hintInk := p.Muted
						switch {
						case haltedCount > 0:
							hintText = fmt.Sprintf("前置步骤失败，已中止后续 %d 步", haltedCount)
							hintInk = p.Red
						case preparing:
							hintText = "正在读取并校验待执行 SQL 文件…"
							hintInk = p.Orange
						case pipelineRunning:
							hintText = "正在按序串行执行，遇错将自动中止…"
							hintInk = p.Orange
						}
						ui.Text(hintText).Style(s.FontSize(11), s.TextColor(hintInk), s.SingleLine(true))

						if executedOrSkippedCount > 0 && !anyRunning {
							resetBtn := linkageChipBtn("rb-reset-"+msgID, p, "refresh", "重置进度", "清空当前清单的执行勾选记录", p.CardBg, p.Border, p.Muted)
							resetBtn.OnClick(func() {
								var fileKeys []string
								for _, it := range items {
									if it.CanonicalKey != "" {
										fileKeys = append(fileKeys, it.CanonicalKey)
									}
								}
								if len(fileKeys) > 0 {
									globalSQLFileStatus.clearEntries(scopeKey, effectiveTargetID, fileKeys)
								}
								rt.mu.Lock()
								rb.StepStates = make(map[string]*persistedRunbookStepState)
								rb.ExpandedSteps = make(map[string]bool)
								for _, step := range steps {
									delete(rt.dbxFileStatus, step.RunKey)
									delete(rt.dbxRuns, step.RunKey)
								}
								rt.mu.Unlock()
								v.linkagesRev.Bump()
							})
						}

						ui.Spacer()

						if snap.HasSession && executedOrSkippedCount > 0 {
							quoteBtn := linkageChipBtn("rb-quote-"+msgID, p, "copy", "填入输入框", "将已执行结果汇总填入输入框，便于补充说明后再发送", p.CardBg, p.Border, p.Ink)
							quoteBtn.OnClick(func() {
								md := formatRunbookSummaryMarkdown(items, displayTarget)
								v.appendQuoteToComposer(md)
							})
							sendLbl := "汇总已执行结果回告会话"
							sendBg, sendBd, sendInk := p.Blue, p.Blue, s.Hex("#FFFFFF")
							if sentNoticeActive {
								sendLbl = "已回告会话"
								sendBg, sendBd = p.Emerald, p.Emerald
							}
							c := ui.Current()
							sendBtn := linkageChipBtn("rb-send-"+msgID, p, "send", sendLbl, "一键将已执行的 SQL 结果汇总发回当前会话", sendBg, sendBd, sendInk)
							sendBtn.OnClick(func() {
								md := formatRunbookSummaryMarkdown(items, displayTarget)
								v.sendTextDirectlyToSession(md)
								rt.mu.Lock()
								rb.SentNoticeUntil = time.Now().Add(2 * time.Second)
								rt.mu.Unlock()
								v.linkagesRev.Bump()
								if c != nil {
									c.After(2*time.Second, func() {
										v.linkagesRev.Bump()
									})
								}
							})
						}
					})
			}
		})
}
