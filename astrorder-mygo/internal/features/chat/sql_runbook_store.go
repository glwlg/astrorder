package chat

import (
	"fmt"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"astrorder.dev/mygo/internal/api"
)

const (
	sqlFileStatusStorageKey    = "astrorder:sql-file-exec-status:v1"
	maxPersistedSQLFileEntries = 500
)

type persistedRunbookStepState struct {
	Status         string `json:"status"` // "succeeded" | "failed" | "skipped" | "halted"
	SummaryText    string `json:"summaryText,omitempty"`
	Error          string `json:"error,omitempty"`
	ElapsedMs      int64  `json:"elapsedMs,omitempty"`
	RowCount       int    `json:"rowCount,omitempty"`
	HasRowCount    bool   `json:"hasRowCount,omitempty"`
	AffectedRows   *int64 `json:"affectedRows,omitempty"`
	StatementCount int    `json:"statementCount,omitempty"`
	TargetLabel    string `json:"targetLabel,omitempty"`
	TargetIsProd   bool   `json:"targetIsProd,omitempty"`
	CompletedAt    int64  `json:"completedAt,omitempty"`
	Manual         bool   `json:"manual,omitempty"`
	RiskLevel      string `json:"riskLevel,omitempty"` // "read_only" | "write" | "destructive"
}

type sqlFileStatusRecord struct {
	persistedRunbookStepState
	TargetID         string `json:"targetId"`
	CanonicalFileKey string `json:"canonicalFileKey"`
	SourcePath       string `json:"sourcePath,omitempty"`
	FileMtimeMs      int64  `json:"fileMtimeMs,omitempty"`
	UpdatedAt        int64  `json:"updatedAt"`
}

type sqlFileStatusEvaluation struct {
	Effective      *sqlFileStatusRecord
	IsStale        bool
	PreviousRecord *sqlFileStatusRecord
	CurrentMtimeMs int64
}

type sqlFileStatusMemStore struct {
	mu             sync.RWMutex
	loaded         bool
	entries        map[string]sqlFileStatusRecord
	observedMtimes map[string]int64
	pathOverride   string
}

var globalSQLFileStatus = &sqlFileStatusMemStore{
	entries:        make(map[string]sqlFileStatusRecord),
	observedMtimes: make(map[string]int64),
}

// SetSQLFileStatusPathForTest overrides the persisted SQL file status path for isolated tests.
func SetSQLFileStatusPathForTest(p string) (restore func()) {
	globalSQLFileStatus.mu.Lock()
	prevPath := globalSQLFileStatus.pathOverride
	prevLoaded := globalSQLFileStatus.loaded
	prevEntries := globalSQLFileStatus.entries
	prevMtimes := globalSQLFileStatus.observedMtimes
	globalSQLFileStatus.pathOverride = p
	globalSQLFileStatus.loaded = false
	globalSQLFileStatus.entries = make(map[string]sqlFileStatusRecord)
	globalSQLFileStatus.observedMtimes = make(map[string]int64)
	globalSQLFileStatus.mu.Unlock()

	return func() {
		globalSQLFileStatus.mu.Lock()
		globalSQLFileStatus.pathOverride = prevPath
		globalSQLFileStatus.loaded = prevLoaded
		globalSQLFileStatus.entries = prevEntries
		globalSQLFileStatus.observedMtimes = prevMtimes
		globalSQLFileStatus.mu.Unlock()
	}
}

func (s *sqlFileStatusMemStore) getPathOverride() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pathOverride
}

func (s *sqlFileStatusMemStore) ensureLoadedLocked() {
	if s.loaded {
		return
	}
	s.loaded = true
	loaded, err := loadSQLFileStatusesPlatform(s.pathOverride)
	if err == nil && len(loaded) > 0 {
		for k, v := range loaded {
			if _, exists := s.entries[k]; !exists {
				s.entries[k] = v
			}
		}
	}
}

func buildSQLFileStatusEntryKey(scopeKey, targetID, canonicalFileKey string) string {
	if scopeKey == "" {
		scopeKey = "global"
	}
	if targetID == "" {
		targetID = "__unbound__"
	}
	return scopeKey + "\x00" + targetID + "\x00" + canonicalFileKey
}

func buildSQLFileMtimeKey(scopeKey, canonicalFileKey string) string {
	if scopeKey == "" {
		scopeKey = "global"
	}
	return scopeKey + "\x00" + canonicalFileKey
}

func (s *sqlFileStatusMemStore) getEntry(scopeKey, targetID, canonicalFileKey string) (*sqlFileStatusRecord, int64) {
	if canonicalFileKey == "" {
		return nil, 0
	}
	s.mu.Lock()
	s.ensureLoadedLocked()
	rec, ok := s.entries[buildSQLFileStatusEntryKey(scopeKey, targetID, canonicalFileKey)]
	mtime := s.observedMtimes[buildSQLFileMtimeKey(scopeKey, canonicalFileKey)]
	s.mu.Unlock()
	if !ok {
		return nil, mtime
	}
	cp := rec
	return &cp, mtime
}

func (s *sqlFileStatusMemStore) getObservedMtime(scopeKey, canonicalFileKey string) int64 {
	if canonicalFileKey == "" {
		return 0
	}
	s.mu.RLock()
	m := s.observedMtimes[buildSQLFileMtimeKey(scopeKey, canonicalFileKey)]
	s.mu.RUnlock()
	return m
}

func (s *sqlFileStatusMemStore) setObservedMtimes(scopeKey string, mtimes map[string]int64) bool {
	if len(mtimes) == 0 {
		return false
	}
	changed := false
	s.mu.Lock()
	for canonicalKey, mt := range mtimes {
		if canonicalKey == "" || mt <= 0 {
			continue
		}
		k := buildSQLFileMtimeKey(scopeKey, canonicalKey)
		if s.observedMtimes[k] != mt {
			s.observedMtimes[k] = mt
			changed = true
		}
	}
	s.mu.Unlock()
	return changed
}

func (s *sqlFileStatusMemStore) setEntry(scopeKey, targetID, canonicalFileKey string, rec sqlFileStatusRecord) {
	if canonicalFileKey == "" {
		return
	}
	now := time.Now().UnixMilli()
	rec.TargetID = targetID
	if rec.TargetID == "" {
		rec.TargetID = "__unbound__"
	}
	rec.CanonicalFileKey = canonicalFileKey
	if rec.CompletedAt <= 0 {
		rec.CompletedAt = now
	}
	rec.UpdatedAt = now

	s.mu.Lock()
	s.ensureLoadedLocked()
	if rec.FileMtimeMs <= 0 {
		if obs := s.observedMtimes[buildSQLFileMtimeKey(scopeKey, canonicalFileKey)]; obs > 0 {
			rec.FileMtimeMs = obs
		}
	}
	s.entries[buildSQLFileStatusEntryKey(scopeKey, rec.TargetID, canonicalFileKey)] = rec
	s.pruneLocked()
	snap := s.cloneEntriesLocked()
	override := s.pathOverride
	s.mu.Unlock()

	_ = saveSQLFileStatusesPlatform(override, snap)
}

func (s *sqlFileStatusMemStore) clearEntry(scopeKey, targetID, canonicalFileKey string) {
	if canonicalFileKey == "" {
		return
	}
	s.mu.Lock()
	s.ensureLoadedLocked()
	k := buildSQLFileStatusEntryKey(scopeKey, targetID, canonicalFileKey)
	if _, ok := s.entries[k]; !ok {
		s.mu.Unlock()
		return
	}
	delete(s.entries, k)
	snap := s.cloneEntriesLocked()
	override := s.pathOverride
	s.mu.Unlock()

	_ = saveSQLFileStatusesPlatform(override, snap)
}

func (s *sqlFileStatusMemStore) clearEntries(scopeKey, targetID string, canonicalFileKeys []string) {
	if len(canonicalFileKeys) == 0 {
		return
	}
	s.mu.Lock()
	s.ensureLoadedLocked()
	changed := false
	for _, ck := range canonicalFileKeys {
		if ck == "" {
			continue
		}
		k := buildSQLFileStatusEntryKey(scopeKey, targetID, ck)
		if _, ok := s.entries[k]; ok {
			delete(s.entries, k)
			changed = true
		}
	}
	if !changed {
		s.mu.Unlock()
		return
	}
	snap := s.cloneEntriesLocked()
	override := s.pathOverride
	s.mu.Unlock()

	_ = saveSQLFileStatusesPlatform(override, snap)
}

func (s *sqlFileStatusMemStore) pruneLocked() {
	if len(s.entries) <= maxPersistedSQLFileEntries {
		return
	}
	type pair struct {
		key string
		ts  int64
	}
	list := make([]pair, 0, len(s.entries))
	for k, v := range s.entries {
		list = append(list, pair{key: k, ts: v.UpdatedAt})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ts > list[j].ts })
	trimmed := make(map[string]sqlFileStatusRecord, maxPersistedSQLFileEntries)
	for i := 0; i < maxPersistedSQLFileEntries && i < len(list); i++ {
		trimmed[list[i].key] = s.entries[list[i].key]
	}
	s.entries = trimmed
}

func (s *sqlFileStatusMemStore) cloneEntriesLocked() map[string]sqlFileStatusRecord {
	out := make(map[string]sqlFileStatusRecord, len(s.entries))
	for k, v := range s.entries {
		out[k] = v
	}
	return out
}

// evaluateSQLFileStatus checks whether a persisted SQL file execution record still matches
// the current file on disk by comparing recorded fileMtimeMs against currentMtimeMs.
func evaluateSQLFileStatus(rec *sqlFileStatusRecord, currentMtimeMs int64) sqlFileStatusEvaluation {
	if rec == nil {
		return sqlFileStatusEvaluation{CurrentMtimeMs: currentMtimeMs}
	}
	if currentMtimeMs <= 0 {
		return sqlFileStatusEvaluation{Effective: rec, CurrentMtimeMs: currentMtimeMs}
	}
	if rec.FileMtimeMs > 0 {
		if rec.FileMtimeMs == currentMtimeMs {
			return sqlFileStatusEvaluation{Effective: rec, CurrentMtimeMs: currentMtimeMs}
		}
		return sqlFileStatusEvaluation{
			Effective:      nil,
			IsStale:        true,
			PreviousRecord: rec,
			CurrentMtimeMs: currentMtimeMs,
		}
	}
	executedAt := rec.CompletedAt
	if executedAt <= 0 {
		executedAt = rec.UpdatedAt
	}
	if executedAt > 0 && currentMtimeMs > executedAt {
		return sqlFileStatusEvaluation{
			Effective:      nil,
			IsStale:        true,
			PreviousRecord: rec,
			CurrentMtimeMs: currentMtimeMs,
		}
	}
	return sqlFileStatusEvaluation{Effective: rec, CurrentMtimeMs: currentMtimeMs}
}

func formatSQLFileMtimeLabel(mtimeMs int64) string {
	if mtimeMs <= 0 {
		return ""
	}
	return time.UnixMilli(mtimeMs).Format("2006-01-02 15:04:05")
}

func resolveSQLFileScopeKey(id projectDBXIdentity, sess api.Session) string {
	if strings.TrimSpace(id.WorkspaceKey) != "" {
		return strings.TrimSpace(id.WorkspaceKey)
	}
	if strings.TrimSpace(id.ProjectKey) != "" {
		return strings.TrimSpace(id.ProjectKey)
	}
	if ws := strings.TrimSpace(sess.Workspace); ws != "" {
		return normalizePathKey(ws)
	}
	if strings.TrimSpace(sess.ID) != "" {
		return "session:" + strings.TrimSpace(sess.ID)
	}
	return "global"
}

func resolveCanonicalSQLFileKey(sourcePath, displayPath, workspace string) string {
	normSrc := normalizePathKey(sourcePath)
	normDisp := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(displayPath), `\`, "/"), "./")
	normDisp = strings.TrimRight(normDisp, "/")
	normWS := normalizePathKey(workspace)

	if normSrc != "" && normWS != "" && normWS != "/" {
		prefix := strings.TrimRight(normWS, "/") + "/"
		if strings.HasPrefix(normSrc, prefix) {
			rel := strings.TrimPrefix(normSrc, prefix)
			if rel != "" {
				return "rel:" + rel
			}
		}
	}
	if normDisp != "" && !strings.HasPrefix(normDisp, "/") && !(len(normDisp) >= 2 && normDisp[1] == ':') {
		return "rel:" + normDisp
	}
	if normSrc != "" {
		return "abs:" + normSrc
	}
	if normDisp != "" {
		return "rel:" + normDisp
	}
	return ""
}

func summarizeSQLRunResult(res *api.DBXExecResult, errText string) (summary string, elapsedMs int64, rowCount int, hasRowCount bool, affected *int64, stmtCount int, finalErr string) {
	if strings.TrimSpace(errText) != "" {
		return strings.TrimSpace(errText), 0, 0, false, nil, 0, strings.TrimSpace(errText)
	}
	if res == nil {
		return "执行完成", 0, 0, false, nil, 0, ""
	}
	stmts := res.Results
	var stmtErr string
	for _, s := range stmts {
		if strings.TrimSpace(s.Error) != "" {
			stmtErr = strings.TrimSpace(s.Error)
			break
		}
	}
	if !res.OK || strings.TrimSpace(res.Error) != "" || stmtErr != "" {
		e := strings.TrimSpace(res.Error)
		if e == "" {
			e = stmtErr
		}
		if e == "" {
			e = "执行失败"
		}
		return e, res.TotalElapsedMs, 0, false, nil, len(stmts), e
	}

	hasResultSet := false
	totalRows := 0
	var totalAff int64
	hasAff := false
	for _, s := range stmts {
		if len(s.Columns) > 0 {
			hasResultSet = true
		}
		totalRows += s.RowCount
		if s.AffectedRows != nil {
			totalAff += *s.AffectedRows
			hasAff = true
		}
	}
	var affPtr *int64
	if hasAff {
		v := totalAff
		affPtr = &v
	}

	var parts []string
	switch {
	case hasResultSet:
		r := fmt.Sprintf("返回 %d 行", totalRows)
		if res.Truncated {
			r += "（已截断）"
		}
		parts = append(parts, r)
	case hasAff:
		parts = append(parts, fmt.Sprintf("影响 %d 行", totalAff))
	case len(stmts) > 1:
		parts = append(parts, fmt.Sprintf("%d 条语句已通过", len(stmts)))
	default:
		parts = append(parts, "执行完成")
	}
	if res.TotalElapsedMs > 0 {
		parts = append(parts, fmt.Sprintf("%d ms", res.TotalElapsedMs))
	}
	return strings.Join(parts, " · "), res.TotalElapsedMs, totalRows, hasResultSet, affPtr, len(stmts), ""
}

func parentDirHint(displayPath, basename string) string {
	norm := strings.ReplaceAll(strings.TrimSpace(displayPath), `\`, "/")
	norm = strings.TrimPrefix(norm, "./")
	if norm == "" || norm == basename {
		return ""
	}
	dir := path.Dir(norm)
	if dir == "." || dir == "/" || dir == "" {
		return ""
	}
	return dir
}
