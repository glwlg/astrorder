// Package workspacewatch provides persistent, debounced directory file watching
// across local Windows paths and remote WSL/SSH workspaces, silently pushing
// structured file events (including high-sensitivity flags) to the configured
// command-center session and automatically recovering watchers after restart.
package workspacewatch

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/store"
	"astrorder.dev/app-server/internal/targetfs"
)

const (
	PluginID                = "workspace-monitor"
	BasePath                = "/api/v1/workspace-watches"
	PrefWorkspaceWatches    = "workspace:watches"
	PrefOfficeCommandCenter = "office:command_center"

	defaultPollInterval     = 2 * time.Second
	defaultDebounceSeconds  = 4
	minDebounceSeconds      = 1
	maxDebounceSeconds      = 60
	maxWatchesCount         = 64
	maxScannedFilesPerWatch = 10000
	maxRecentEvents         = 50
	remoteListMaxDepth      = 5
	maxHTTPBodyBytes        = 64 * 1024
)

var (
	ErrWatchNotFound      = errors.New("未找到对应目录监听规则")
	ErrWatchPathRequired  = errors.New("监听目录路径不能为空")
	ErrWatchPathInvalid   = errors.New("监听目录路径必须为绝对路径")
	ErrWatchPathForbidden = errors.New("监听目录路径超出允许的工作区范围")
	ErrDisabled           = errors.New("workspace-monitor plugin is disabled")
)

// BrowserAuthorizer matches settingsapi / httpapi browser auth.
type BrowserAuthorizer interface {
	AuthorizeBrowser(*http.Request) *auth.Error
}

// Publisher publishes live silent events to EventHub.
type Publisher interface {
	Publish(ctx context.Context, eventType string, data map[string]any) error
}

// SessionSubmitter delivers a silent message to a target session.
type SessionSubmitter func(ctx context.Context, payload map[string]any) (map[string]any, error)

// Options configures the WorkspaceWatch service.
type Options struct {
	Store         *store.Store
	Authorizer    BrowserAuthorizer
	IsEnabled     func(context.Context) bool
	Resolver      *targetfs.Resolver
	AllowedRoots  []string
	SessionSubmit SessionSubmitter
	EventPub      Publisher
	PollInterval  time.Duration
	Logger        *slog.Logger
}

// WatchRule is a persisted directory sentinel rule.
type WatchRule struct {
	ID               string   `json:"id"`
	Name             string   `json:"name,omitempty"`
	Path             string   `json:"path"`
	ConnectionID     string   `json:"connection_id,omitempty"`
	Recursive        bool     `json:"recursive"`
	DebounceSeconds  int      `json:"debounce_seconds"`
	IgnorePatterns   []string `json:"ignore_patterns,omitempty"`
	TargetSessionKey string   `json:"target_session_key,omitempty"`
	ProjectName      string   `json:"project_name,omitempty"`
	Enabled          bool     `json:"enabled"`
	CreatedAt        string   `json:"created_at"`
	UpdatedAt        string   `json:"updated_at"`
	LastScanAt       string   `json:"last_scan_at,omitempty"`
	LastEventAt      string   `json:"last_event_at,omitempty"`
	LastError        string   `json:"last_error,omitempty"`
}

// FileEvent records one debounced file creation or modification event.
type FileEvent struct {
	ID               string   `json:"id"`
	RuleID           string   `json:"rule_id"`
	RuleName         string   `json:"rule_name,omitempty"`
	Path             string   `json:"path"`
	RelativePath     string   `json:"relative_path"`
	EventType        string   `json:"event_type"` // "created" | "modified"
	ProjectName      string   `json:"project_name,omitempty"`
	Sensitivity      string   `json:"sensitivity"`
	HitSensitivity   bool     `json:"hit_sensitivity"`
	MatchedRules     []string `json:"matched_rules,omitempty"`
	TargetSessionKey string   `json:"target_session_key,omitempty"`
	Delivered        bool     `json:"delivered"`
	Error            string   `json:"error,omitempty"`
	DetectedAt       string   `json:"detected_at"`
}

// AddRequest configures a new or updated watch rule.
type AddRequest struct {
	Name             string   `json:"name,omitempty"`
	Path             string   `json:"path"`
	ConnectionID     string   `json:"connection_id,omitempty"`
	Recursive        *bool    `json:"recursive,omitempty"`
	DebounceSeconds  int      `json:"debounce_seconds,omitempty"`
	IgnorePatterns   []string `json:"ignore_patterns,omitempty"`
	TargetSessionKey string   `json:"target_session_key,omitempty"`
	ProjectName      string   `json:"project_name,omitempty"`
	Enabled          *bool    `json:"enabled,omitempty"`
}

// UpdateRequest applies partial edits to an existing watch rule.
type UpdateRequest struct {
	Name             *string   `json:"name,omitempty"`
	Path             *string   `json:"path,omitempty"`
	ConnectionID     *string   `json:"connection_id,omitempty"`
	Recursive        *bool     `json:"recursive,omitempty"`
	DebounceSeconds  *int      `json:"debounce_seconds,omitempty"`
	IgnorePatterns   *[]string `json:"ignore_patterns,omitempty"`
	TargetSessionKey *string   `json:"target_session_key,omitempty"`
	ProjectName      *string   `json:"project_name,omitempty"`
	Enabled          *bool     `json:"enabled,omitempty"`
}

type fileFingerprint struct {
	Size        int64
	ModTimeNano int64
}

type pendingChange struct {
	fullPath    string
	relPath     string
	eventType   string // "created" | "modified"
	firstSeenAt time.Time
	lastSeenAt  time.Time
}

type ruleRuntimeState struct {
	initialized bool
	baseline    map[string]fileFingerprint
	pending     map[string]*pendingChange
	lastScanAt  string
	lastEventAt string
	lastError   string
}

// Service manages persisted directory watches, background polling, debounce
// coalescing, and silent command-center notifications.
type Service struct {
	options Options
	logger  *slog.Logger

	mu           sync.Mutex
	runtimeState map[string]*ruleRuntimeState
	recentEvents []FileEvent
	nowFunc      func() time.Time
}

// NewService constructs a workspace watch service.
func NewService(options Options) *Service {
	if options.PollInterval <= 0 {
		options.PollInterval = defaultPollInterval
	}
	logger := options.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		options: Options{
			Store:         options.Store,
			Authorizer:    options.Authorizer,
			IsEnabled:     options.IsEnabled,
			Resolver:      options.Resolver,
			AllowedRoots:  append([]string(nil), options.AllowedRoots...),
			SessionSubmit: options.SessionSubmit,
			EventPub:      options.EventPub,
			PollInterval:  options.PollInterval,
			Logger:        options.Logger,
		},
		logger:       logger,
		runtimeState: map[string]*ruleRuntimeState{},
		recentEvents: []FileEvent{},
		nowFunc:      func() time.Time { return time.Now().UTC() },
	}
}

func randomID(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

func isAbsoluteWatchPath(p string) bool {
	s := strings.TrimSpace(p)
	if s == "" || strings.ContainsAny(s, "\x00\r\n") {
		return false
	}
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, `\\`) {
		return true
	}
	if len(s) >= 3 &&
		((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z')) &&
		s[1] == ':' &&
		(s[2] == '/' || s[2] == '\\') {
		return true
	}
	return false
}

func normalizeWatchPathKey(connID, rawPath string) string {
	conn := strings.TrimSpace(connID)
	if conn == "" {
		conn = "local"
	}
	norm := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(rawPath), "\\", "/"), "/")
	if norm == "" && strings.HasPrefix(strings.TrimSpace(rawPath), "/") {
		norm = "/"
	}
	return strings.ToLower(conn) + "::" + strings.ToLower(norm)
}

func inferWatchLabel(rawPath string) string {
	norm := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(rawPath), "\\", "/"), "/")
	if idx := strings.LastIndex(norm, "/"); idx >= 0 && idx+1 < len(norm) {
		return norm[idx+1:]
	}
	return norm
}

func clampDebounce(seconds int) int {
	if seconds <= 0 {
		return defaultDebounceSeconds
	}
	if seconds < minDebounceSeconds {
		return minDebounceSeconds
	}
	if seconds > maxDebounceSeconds {
		return maxDebounceSeconds
	}
	return seconds
}

func normalizeTargetSessionKey(raw string) (string, error) {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return "", nil
	}
	parts := strings.SplitN(clean, "::", 2)
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return "", fmt.Errorf("target_session_key 格式无效（需 agent_id::session_id）")
	}
	return strings.TrimSpace(parts[0]) + "::" + strings.TrimSpace(parts[1]), nil
}

func normalizeIgnorePatterns(raw []string) []string {
	out := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, entry := range raw {
		for _, part := range strings.Split(entry, ",") {
			p := strings.TrimSpace(part)
			if p == "" {
				continue
			}
			k := strings.ToLower(p)
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, p)
		}
	}
	return out
}

func (s *Service) loadRulesLocked(ctx context.Context) ([]WatchRule, error) {
	if s == nil || s.options.Store == nil {
		return []WatchRule{}, nil
	}
	pref, err := s.options.Store.GetPreference(ctx, PrefWorkspaceWatches)
	if err != nil {
		return nil, err
	}
	if !pref.Exists || pref.Value == nil {
		return []WatchRule{}, nil
	}
	raw, err := json.Marshal(pref.Value)
	if err != nil {
		return []WatchRule{}, nil
	}
	var list []WatchRule
	if err := json.Unmarshal(raw, &list); err != nil {
		return []WatchRule{}, nil
	}
	for i := range list {
		list[i].DebounceSeconds = clampDebounce(list[i].DebounceSeconds)
		if rt, ok := s.runtimeState[list[i].ID]; ok {
			list[i].LastScanAt = rt.lastScanAt
			list[i].LastEventAt = rt.lastEventAt
			list[i].LastError = rt.lastError
		}
	}
	return list, nil
}

func (s *Service) saveRulesLocked(ctx context.Context, rules []WatchRule) error {
	if s == nil || s.options.Store == nil {
		return errors.New("store unavailable")
	}
	if len(rules) > maxWatchesCount {
		rules = rules[:maxWatchesCount]
	}
	return s.options.Store.SetPreference(ctx, PrefWorkspaceWatches, rules, true)
}

// DefaultCommandCenterSession returns the configured office:command_center session_key (if any).
func (s *Service) DefaultCommandCenterSession(ctx context.Context) string {
	if s == nil || s.options.Store == nil {
		return ""
	}
	pref, err := s.options.Store.GetPreference(ctx, PrefOfficeCommandCenter)
	if err != nil || !pref.Exists || pref.Value == nil {
		return ""
	}
	raw, err := json.Marshal(pref.Value)
	if err != nil {
		return ""
	}
	var cfg struct {
		SessionKey string `json:"session_key"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return ""
	}
	return strings.TrimSpace(cfg.SessionKey)
}

// List returns all watch rules, the default command-center session key, and recent events.
func (s *Service) List(ctx context.Context) ([]WatchRule, string, []FileEvent, error) {
	s.mu.Lock()
	rules, err := s.loadRulesLocked(ctx)
	events := append([]FileEvent(nil), s.recentEvents...)
	s.mu.Unlock()
	if err != nil {
		return nil, "", nil, err
	}
	return rules, s.DefaultCommandCenterSession(ctx), events, nil
}

// Add creates (or idempotently updates by path+connection) a directory watch rule
// and immediately captures its initial baseline snapshot.
func (s *Service) Add(ctx context.Context, req AddRequest) (WatchRule, error) {
	cleanPath := strings.TrimSpace(req.Path)
	if cleanPath == "" {
		return WatchRule{}, ErrWatchPathRequired
	}
	if !isAbsoluteWatchPath(cleanPath) {
		return WatchRule{}, ErrWatchPathInvalid
	}
	targetSK, err := normalizeTargetSessionKey(req.TargetSessionKey)
	if err != nil {
		return WatchRule{}, err
	}
	connID := strings.TrimSpace(req.ConnectionID)
	if connID == "local" {
		connID = ""
	}
	if err := s.validateWatchPath(ctx, connID, cleanPath); err != nil {
		return WatchRule{}, err
	}
	recursive := true
	if req.Recursive != nil {
		recursive = *req.Recursive
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	debounce := clampDebounce(req.DebounceSeconds)
	ignores := normalizeIgnorePatterns(req.IgnorePatterns)
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = inferWatchLabel(cleanPath)
	}
	projectName := strings.TrimSpace(req.ProjectName)
	if projectName == "" {
		projectName = s.inferProjectName(ctx, connID, cleanPath)
	}

	nowStr := s.nowFunc().Format(time.RFC3339)
	dedupeKey := normalizeWatchPathKey(connID, cleanPath)

	s.mu.Lock()
	rules, err := s.loadRulesLocked(ctx)
	if err != nil {
		s.mu.Unlock()
		return WatchRule{}, err
	}

	var rule WatchRule
	updatedIdx := -1
	for i := range rules {
		if normalizeWatchPathKey(rules[i].ConnectionID, rules[i].Path) == dedupeKey {
			updatedIdx = i
			break
		}
	}
	if updatedIdx >= 0 {
		rule = rules[updatedIdx]
		rule.Path = cleanPath
		rule.ConnectionID = connID
		if strings.TrimSpace(req.Name) != "" {
			rule.Name = name
		}
		rule.Recursive = recursive
		if req.DebounceSeconds > 0 {
			rule.DebounceSeconds = debounce
		}
		if req.IgnorePatterns != nil {
			rule.IgnorePatterns = ignores
		}
		if strings.TrimSpace(req.TargetSessionKey) != "" {
			rule.TargetSessionKey = targetSK
		}
		if strings.TrimSpace(req.ProjectName) != "" || rule.ProjectName == "" {
			rule.ProjectName = projectName
		}
		rule.Enabled = enabled
		rule.UpdatedAt = nowStr
		rules[updatedIdx] = rule
	} else {
		if len(rules) >= maxWatchesCount {
			s.mu.Unlock()
			return WatchRule{}, fmt.Errorf("最多可配置 %d 条目录监听规则", maxWatchesCount)
		}
		rule = WatchRule{
			ID:               randomID("watch_"),
			Name:             name,
			Path:             cleanPath,
			ConnectionID:     connID,
			Recursive:        recursive,
			DebounceSeconds:  debounce,
			IgnorePatterns:   ignores,
			TargetSessionKey: targetSK,
			ProjectName:      projectName,
			Enabled:          enabled,
			CreatedAt:        nowStr,
			UpdatedAt:        nowStr,
		}
		rules = append([]WatchRule{rule}, rules...)
	}
	if err := s.saveRulesLocked(ctx, rules); err != nil {
		s.mu.Unlock()
		return WatchRule{}, err
	}
	// Reset baseline for this rule so next scan builds clean snapshot without flooding old files
	delete(s.runtimeState, rule.ID)
	s.mu.Unlock()

	// Eagerly capture initial baseline snapshot (best-effort) so immediate subsequent writes are detected
	if rule.Enabled {
		s.primeRuleBaseline(ctx, rule)
	}
	s.publishChanged(ctx, rule.ID, "add")
	return rule, nil
}

// Update modifies an existing watch rule.
func (s *Service) Update(ctx context.Context, id string, req UpdateRequest) (WatchRule, error) {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return WatchRule{}, ErrWatchNotFound
	}
	s.mu.Lock()
	rules, err := s.loadRulesLocked(ctx)
	if err != nil {
		s.mu.Unlock()
		return WatchRule{}, err
	}
	idx := -1
	for i := range rules {
		if rules[i].ID == cleanID {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return WatchRule{}, ErrWatchNotFound
	}
	rule := rules[idx]
	resetBaseline := false
	if req.Name != nil {
		rule.Name = strings.TrimSpace(*req.Name)
	}
	if req.Path != nil {
		p := strings.TrimSpace(*req.Path)
		if p == "" {
			s.mu.Unlock()
			return WatchRule{}, ErrWatchPathRequired
		}
		if !isAbsoluteWatchPath(p) {
			s.mu.Unlock()
			return WatchRule{}, ErrWatchPathInvalid
		}
		if p != rule.Path {
			rule.Path = p
			resetBaseline = true
		}
	}
	if req.ConnectionID != nil {
		c := strings.TrimSpace(*req.ConnectionID)
		if c == "local" {
			c = ""
		}
		if c != rule.ConnectionID {
			rule.ConnectionID = c
			resetBaseline = true
		}
	}
	if req.Recursive != nil && *req.Recursive != rule.Recursive {
		rule.Recursive = *req.Recursive
		resetBaseline = true
	}
	if req.DebounceSeconds != nil {
		rule.DebounceSeconds = clampDebounce(*req.DebounceSeconds)
	}
	if req.IgnorePatterns != nil {
		rule.IgnorePatterns = normalizeIgnorePatterns(*req.IgnorePatterns)
	}
	if req.TargetSessionKey != nil {
		sk, err := normalizeTargetSessionKey(*req.TargetSessionKey)
		if err != nil {
			s.mu.Unlock()
			return WatchRule{}, err
		}
		rule.TargetSessionKey = sk
	}
	if req.ProjectName != nil {
		rule.ProjectName = strings.TrimSpace(*req.ProjectName)
	}
	if req.Enabled != nil {
		if *req.Enabled && !rule.Enabled {
			resetBaseline = true
		}
		rule.Enabled = *req.Enabled
	}
	if req.Path != nil || req.ConnectionID != nil || (req.Enabled != nil && *req.Enabled) {
		valConn := rule.ConnectionID
		valPath := rule.Path
		s.mu.Unlock()
		if err := s.validateWatchPath(ctx, valConn, valPath); err != nil {
			return WatchRule{}, err
		}
		s.mu.Lock()
		// Re-load rules after releasing lock so concurrent mutations are preserved.
		rules, err = s.loadRulesLocked(ctx)
		if err != nil {
			s.mu.Unlock()
			return WatchRule{}, err
		}
		idx = -1
		for i := range rules {
			if rules[i].ID == cleanID {
				idx = i
				break
			}
		}
		if idx < 0 {
			s.mu.Unlock()
			return WatchRule{}, ErrWatchNotFound
		}
	}
	rule.UpdatedAt = s.nowFunc().Format(time.RFC3339)
	rules[idx] = rule
	if err := s.saveRulesLocked(ctx, rules); err != nil {
		s.mu.Unlock()
		return WatchRule{}, err
	}
	if resetBaseline {
		delete(s.runtimeState, rule.ID)
	}
	s.mu.Unlock()

	if resetBaseline && rule.Enabled {
		s.primeRuleBaseline(ctx, rule)
	}
	s.publishChanged(ctx, rule.ID, "update")
	return rule, nil
}

// Remove deletes a watch rule by ID or matching path.
func (s *Service) Remove(ctx context.Context, idOrPath string) (WatchRule, bool, error) {
	needle := strings.TrimSpace(idOrPath)
	if needle == "" {
		return WatchRule{}, false, ErrWatchNotFound
	}
	normNeedlePath := strings.ToLower(strings.TrimRight(strings.ReplaceAll(needle, "\\", "/"), "/"))

	s.mu.Lock()
	rules, err := s.loadRulesLocked(ctx)
	if err != nil {
		s.mu.Unlock()
		return WatchRule{}, false, err
	}
	var removed WatchRule
	next := make([]WatchRule, 0, len(rules))
	found := false
	for _, r := range rules {
		rNormPath := strings.ToLower(strings.TrimRight(strings.ReplaceAll(r.Path, "\\", "/"), "/"))
		if !found && (r.ID == needle || rNormPath == normNeedlePath) {
			removed = r
			found = true
			continue
		}
		next = append(next, r)
	}
	if !found {
		s.mu.Unlock()
		return WatchRule{}, false, nil
	}
	if err := s.saveRulesLocked(ctx, next); err != nil {
		s.mu.Unlock()
		return WatchRule{}, false, err
	}
	delete(s.runtimeState, removed.ID)
	s.mu.Unlock()

	s.publishChanged(ctx, removed.ID, "remove")
	return removed, true, nil
}

func (s *Service) publishChanged(ctx context.Context, ruleID, action string) {
	if s.options.EventPub == nil {
		return
	}
	_ = s.options.EventPub.Publish(ctx, "workspace_watches.changed", map[string]any{
		"rule_id": ruleID,
		"action":  action,
	})
}

func (s *Service) inferProjectName(ctx context.Context, connID, watchPath string) string {
	if s == nil || s.options.Store == nil {
		return inferWatchLabel(watchPath)
	}
	projects, err := s.options.Store.ListProjects(ctx)
	if err != nil {
		return inferWatchLabel(watchPath)
	}
	normWatch := strings.ToLower(strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(watchPath), "\\", "/"), "/"))
	wantScope := store.MachineScope(connID, "")
	bestLen := -1
	bestName := ""
	for _, p := range projects {
		pWS, _ := p["workspace"].(string)
		pName, _ := p["project_name"].(string)
		pConn, _ := p["connection_id"].(string)
		pSrc, _ := p["source_id"].(string)
		if connID != "" && store.MachineScope(pConn, pSrc) != wantScope {
			continue
		}
		normP := strings.ToLower(strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(pWS), "\\", "/"), "/"))
		if normP == "" {
			continue
		}
		if normWatch == normP || strings.HasPrefix(normWatch, normP+"/") {
			if len(normP) > bestLen && strings.TrimSpace(pName) != "" {
				bestLen = len(normP)
				bestName = strings.TrimSpace(pName)
			}
		}
	}
	if bestName != "" {
		return bestName
	}
	return inferWatchLabel(watchPath)
}

// Run starts the background directory watcher loop and auto-recovers all persisted
// watch rules until ctx is canceled.
func (s *Service) Run(ctx context.Context) {
	if s == nil || ctx == nil {
		return
	}
	// Prime baselines on startup so restarting App Server never replays pre-existing files.
	s.ScanOnce(ctx)

	ticker := time.NewTicker(s.options.PollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.ScanOnce(ctx)
		}
	}
}

func (s *Service) primeRuleBaseline(ctx context.Context, rule WatchRule) {
	snap, err := s.scanRuleSnapshot(ctx, rule)
	nowStr := s.nowFunc().Format(time.RFC3339)
	s.mu.Lock()
	defer s.mu.Unlock()
	rt := s.ensureRuntimeLocked(rule.ID)
	rt.lastScanAt = nowStr
	if err != nil {
		rt.lastError = err.Error()
		return
	}
	rt.initialized = true
	rt.baseline = snap
	rt.lastError = ""
}

func (s *Service) ensureRuntimeLocked(ruleID string) *ruleRuntimeState {
	rt, ok := s.runtimeState[ruleID]
	if !ok {
		rt = &ruleRuntimeState{
			baseline: map[string]fileFingerprint{},
			pending:  map[string]*pendingChange{},
		}
		s.runtimeState[ruleID] = rt
	}
	return rt
}

func (s *Service) isPluginEnabled(ctx context.Context) bool {
	if s == nil {
		return false
	}
	if s.options.IsEnabled != nil {
		return s.options.IsEnabled(ctx)
	}
	if s.options.Store != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		if pref, err := s.options.Store.GetPreference(ctx, store.PrefPluginsEnabled); err == nil && pref.Exists {
			if saved, ok := pref.Value.(map[string]any); ok {
				if flag, exists := saved[PluginID].(bool); exists {
					return flag
				}
			}
		}
	}
	return true
}

// ScanOnce runs one full scan + debounce flush pass across all enabled watch rules.
// Exported for deterministic unit testing.
func (s *Service) ScanOnce(ctx context.Context) {
	if s == nil || s.options.Store == nil {
		return
	}
	if !s.isPluginEnabled(ctx) {
		return
	}
	s.mu.Lock()
	rules, err := s.loadRulesLocked(ctx)
	s.mu.Unlock()
	if err != nil || len(rules) == 0 {
		return
	}

	now := s.nowFunc()
	nowStr := now.Format(time.RFC3339)

	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		snap, scanErr := s.scanRuleSnapshot(ctx, rule)

		var readyToFlush []*pendingChange
		s.mu.Lock()
		rt := s.ensureRuntimeLocked(rule.ID)
		rt.lastScanAt = nowStr
		if scanErr != nil {
			rt.lastError = scanErr.Error()
		} else {
			rt.lastError = ""
			if !rt.initialized {
				rt.initialized = true
				rt.baseline = snap
			} else {
				// Diff snapshot against baseline
				for rel, fp := range snap {
					prev, existed := rt.baseline[rel]
					if !existed {
						full := joinRulePath(rule.Path, rel)
						if existing, ok := rt.pending[rel]; ok {
							existing.lastSeenAt = now
							existing.fullPath = full
						} else {
							rt.pending[rel] = &pendingChange{
								fullPath:    full,
								relPath:     rel,
								eventType:   "created",
								firstSeenAt: now,
								lastSeenAt:  now,
							}
						}
					} else if fp.Size != prev.Size || (fp.ModTimeNano != 0 && prev.ModTimeNano != 0 && fp.ModTimeNano != prev.ModTimeNano) {
						full := joinRulePath(rule.Path, rel)
						if existing, ok := rt.pending[rel]; ok {
							// Preserve "created" if file was created & written within debounce window
							existing.lastSeenAt = now
							existing.fullPath = full
						} else {
							rt.pending[rel] = &pendingChange{
								fullPath:    full,
								relPath:     rel,
								eventType:   "modified",
								firstSeenAt: now,
								lastSeenAt:  now,
							}
						}
					}
				}
				rt.baseline = snap
			}
		}

		debounceDur := time.Duration(clampDebounce(rule.DebounceSeconds)) * time.Second
		for rel, ch := range rt.pending {
			if now.Sub(ch.lastSeenAt) >= debounceDur {
				readyToFlush = append(readyToFlush, ch)
				delete(rt.pending, rel)
			}
		}
		s.mu.Unlock()

		if len(readyToFlush) > 0 {
			sort.Slice(readyToFlush, func(i, j int) bool {
				return readyToFlush[i].relPath < readyToFlush[j].relPath
			})
			s.dispatchChanges(ctx, rule, readyToFlush, now)
		}
	}
}

func joinRulePath(root, rel string) string {
	relSlash := strings.TrimPrefix(strings.ReplaceAll(rel, "\\", "/"), "/")
	if strings.Contains(root, "\\") && !strings.HasPrefix(root, "/") {
		return strings.TrimRight(root, "\\") + "\\" + strings.ReplaceAll(relSlash, "/", "\\")
	}
	return strings.TrimRight(root, "/") + "/" + relSlash
}

func isDefaultIgnoredEntry(name string, isDir bool) bool {
	if name == "" {
		return true
	}
	if strings.HasPrefix(name, ".") {
		return true
	}
	low := strings.ToLower(name)
	if isDir {
		switch low {
		case "node_modules", "__pycache__", "dist", "target", "$recycle.bin", "system volume information":
			return true
		}
		return false
	}
	// Office temp lock files (~$foo.docx, ~WRL0001.tmp) & editor/browser temp files
	if strings.HasPrefix(name, "~$") || strings.HasPrefix(name, "~") || strings.HasSuffix(name, "~") {
		return true
	}
	switch low {
	case "thumbs.db", "desktop.ini":
		return true
	}
	for _, suf := range []string{".tmp", ".temp", ".part", ".crdownload", ".swp", ".swo", ".swx", ".bak"} {
		if strings.HasSuffix(low, suf) {
			return true
		}
	}
	return false
}

// ShouldIgnorePath reports whether a directory or file entry should be skipped by the sentinel.
func ShouldIgnorePath(name, relPath string, isDir bool, extraPatterns []string) bool {
	if isDefaultIgnoredEntry(name, isDir) {
		return true
	}
	// Check every segment of relPath for hidden/ignored directories
	for _, seg := range strings.Split(strings.ReplaceAll(relPath, "\\", "/"), "/") {
		if seg != "" && strings.HasPrefix(seg, ".") {
			return true
		}
	}
	if len(extraPatterns) > 0 {
		hits := store.MatchSensitivityRules(extraPatterns, name, relPath)
		if len(hits) > 0 {
			return true
		}
	}
	return false
}

func isRemoteWatchPath(connID, rawPath string) bool {
	c := strings.TrimSpace(connID)
	if c != "" && c != targetfs.LocalConnectionID {
		return true
	}
	return runtime.GOOS == "windows" && strings.HasPrefix(strings.TrimSpace(rawPath), "/")
}

func hasDotDotPathSegment(rawPath string) bool {
	norm := strings.ReplaceAll(strings.TrimSpace(rawPath), "\\", "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func canonicalExistingDir(raw string) (string, error) {
	abs, err := filepath.Abs(filepath.Clean(strings.TrimSpace(raw)))
	if err != nil {
		return "", err
	}
	canonical, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(canonical)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("监听路径不是目录: %s", raw)
	}
	return filepath.Clean(canonical), nil
}

func isPathWithinRoot(candidate, root string) bool {
	rel, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

func validateLocalPathWithinAllowedRoots(rawPath string, allowedRoots []string) (string, error) {
	canonical, err := canonicalExistingDir(rawPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("%w: %v", ErrWatchPathInvalid, err)
		}
		return "", err
	}
	if len(allowedRoots) == 0 {
		return canonical, nil
	}
	for _, rawRoot := range allowedRoots {
		if strings.TrimSpace(rawRoot) == "" {
			continue
		}
		canonicalRoot, rootErr := canonicalExistingDir(rawRoot)
		if rootErr != nil {
			continue
		}
		if isPathWithinRoot(canonical, canonicalRoot) {
			return canonical, nil
		}
	}
	return "", ErrWatchPathForbidden
}

func (s *Service) validateWatchPath(ctx context.Context, connID, rawPath string) error {
	cleanPath := strings.TrimSpace(rawPath)
	if cleanPath == "" {
		return ErrWatchPathRequired
	}
	if !isAbsoluteWatchPath(cleanPath) {
		return ErrWatchPathInvalid
	}
	if hasDotDotPathSegment(cleanPath) {
		return ErrWatchPathForbidden
	}

	if isRemoteWatchPath(connID, cleanPath) {
		if s.options.Resolver == nil {
			return errors.New("远程文件系统解析器不可用")
		}
		cleanConn := strings.TrimSpace(connID)
		if cleanConn == "" {
			return errors.New("远程监听规则必须显式指定 connection_id")
		}
		checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		// Never inject unauthorized ExtraRoots; enforce the connection's AllowedRoots sandbox.
		if _, err := s.options.Resolver.Resolve(checkCtx, targetfs.ResolveRequest{
			Workspace:    cleanPath,
			ConnectionID: cleanConn,
		}); err != nil {
			return mapResolverWatchError(err)
		}
		return nil
	}

	if len(s.options.AllowedRoots) > 0 {
		if _, err := validateLocalPathWithinAllowedRoots(cleanPath, s.options.AllowedRoots); err != nil {
			return err
		}
	}
	if s.options.Resolver != nil {
		// Delegate through targetfs.Resolver (EvalSymlinks + filepath.Rel against AllowedRoots)
		// without injecting ExtraRoots.
		if _, err := s.options.Resolver.Resolve(ctx, targetfs.ResolveRequest{
			Workspace:    cleanPath,
			ConnectionID: targetfs.LocalConnectionID,
		}); err != nil {
			return mapResolverWatchError(err)
		}
	}
	return nil
}

func mapResolverWatchError(err error) error {
	if err == nil {
		return nil
	}
	var fsErr *targetfs.Error
	if errors.As(err, &fsErr) {
		switch fsErr.Status {
		case http.StatusForbidden:
			return fmt.Errorf("%w: %s", ErrWatchPathForbidden, fsErr.Detail)
		case http.StatusUnprocessableEntity:
			return fmt.Errorf("%w: %s", ErrWatchPathInvalid, fsErr.Detail)
		}
	}
	return err
}

func (s *Service) scanRuleSnapshot(ctx context.Context, rule WatchRule) (map[string]fileFingerprint, error) {
	if isRemoteWatchPath(rule.ConnectionID, rule.Path) {
		return s.scanRemoteSnapshot(ctx, rule)
	}
	return s.scanLocalSnapshot(ctx, rule)
}

func (s *Service) scanLocalSnapshot(ctx context.Context, rule WatchRule) (map[string]fileFingerprint, error) {
	if err := s.validateWatchPath(ctx, targetfs.LocalConnectionID, rule.Path); err != nil {
		return nil, err
	}
	rootCanonical, err := canonicalExistingDir(rule.Path)
	if err != nil {
		return nil, fmt.Errorf("无法访问监听目录: %w", err)
	}

	snap := make(map[string]fileFingerprint)
	count := 0

	walkErr := filepath.WalkDir(rootCanonical, func(curPath string, d fs.DirEntry, err error) error {
		if err != nil {
			if curPath == rootCanonical {
				return err
			}
			return nil
		}
		if curPath == rootCanonical {
			return nil
		}
		if !isPathWithinRoot(curPath, rootCanonical) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		// Prevent symlink escapes outside the watched canonical root or AllowedRoots.
		if d.Type()&os.ModeSymlink != 0 {
			resolvedTarget, symErr := filepath.EvalSymlinks(curPath)
			if symErr != nil || !isPathWithinRoot(filepath.Clean(resolvedTarget), rootCanonical) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		rel, rErr := filepath.Rel(rootCanonical, curPath)
		if rErr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if ShouldIgnorePath(d.Name(), relSlash, d.IsDir(), rule.IgnorePatterns) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if !rule.Recursive {
				return filepath.SkipDir
			}
			return nil
		}
		if count >= maxScannedFilesPerWatch {
			return fs.SkipAll
		}
		fi, infoErr := d.Info()
		if infoErr != nil {
			return nil
		}
		snap[relSlash] = fileFingerprint{
			Size:        fi.Size(),
			ModTimeNano: fi.ModTime().UTC().UnixNano(),
		}
		count++
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}
	return snap, nil
}

func (s *Service) scanRemoteSnapshot(ctx context.Context, rule WatchRule) (map[string]fileFingerprint, error) {
	if s.options.Resolver == nil {
		return nil, errors.New("远程文件系统解析器不可用")
	}
	if hasDotDotPathSegment(rule.Path) {
		return nil, ErrWatchPathForbidden
	}
	connID := strings.TrimSpace(rule.ConnectionID)
	if connID == "" {
		return nil, errors.New("远程监听规则必须显式指定 connection_id")
	}

	scanCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	// Strictly enforce Resolver AllowedRoots without injecting unauthorized ExtraRoots.
	resolved, err := s.options.Resolver.Resolve(scanCtx, targetfs.ResolveRequest{
		Workspace:    rule.Path,
		ConnectionID: connID,
	})
	if err != nil {
		return nil, mapResolverWatchError(err)
	}
	depth := 1
	if rule.Recursive {
		depth = remoteListMaxDepth
	}
	listed, err := resolved.FileSystem.List(scanCtx, targetfs.ListRequest{
		Path:       rule.Path,
		Depth:      depth,
		HideHidden: true,
	})
	if err != nil {
		return nil, err
	}

	snap := make(map[string]fileFingerprint)
	rootNorm := strings.TrimRight(strings.ReplaceAll(rule.Path, "\\", "/"), "/")
	var visit func(entries []targetfs.Entry)
	visit = func(entries []targetfs.Entry) {
		for _, e := range entries {
			if len(snap) >= maxScannedFilesPerWatch {
				return
			}
			ePath := strings.ReplaceAll(e.Path, "\\", "/")
			rel := strings.TrimPrefix(strings.TrimPrefix(ePath, rootNorm), "/")
			if rel == "" {
				rel = e.Name
			}
			if ShouldIgnorePath(e.Name, rel, e.IsDir, rule.IgnorePatterns) {
				continue
			}
			if e.IsDir {
				if rule.Recursive && e.Children != nil {
					visit(*e.Children)
				}
				continue
			}
			snap[rel] = fileFingerprint{Size: e.Size}
		}
	}
	visit(listed.Items)
	return snap, nil
}

func (s *Service) dispatchChanges(ctx context.Context, rule WatchRule, changes []*pendingChange, now time.Time) {
	govCfg, _ := s.options.Store.ReadProjectGovernance(ctx)
	targetSK := strings.TrimSpace(rule.TargetSessionKey)
	if targetSK == "" {
		targetSK = s.DefaultCommandCenterSession(ctx)
	}
	projectName := strings.TrimSpace(rule.ProjectName)
	if projectName == "" {
		projectName = s.inferProjectName(ctx, rule.ConnectionID, rule.Path)
	}

	nowStr := now.Format(time.RFC3339)
	events := make([]FileEvent, 0, len(changes))
	anySensitive := false
	allMatchedRules := []string{}
	seenRule := map[string]bool{}

	for _, ch := range changes {
		eval := store.EvaluateSensitivity(govCfg, "", "", rule.ConnectionID, rule.Path, "", []string{ch.fullPath, ch.relPath})
		if eval.Hit {
			anySensitive = true
			for _, mr := range eval.MatchedRules {
				if !seenRule[mr] {
					seenRule[mr] = true
					allMatchedRules = append(allMatchedRules, mr)
				}
			}
		}
		events = append(events, FileEvent{
			ID:               randomID("wev_"),
			RuleID:           rule.ID,
			RuleName:         rule.Name,
			Path:             ch.fullPath,
			RelativePath:     ch.relPath,
			EventType:        ch.eventType,
			ProjectName:      projectName,
			Sensitivity:      eval.Level,
			HitSensitivity:   eval.Hit,
			MatchedRules:     eval.MatchedRules,
			TargetSessionKey: targetSK,
			DetectedAt:       nowStr,
		})
	}

	delivered := false
	deliveryErr := ""
	if targetSK != "" && s.options.SessionSubmit != nil {
		parts := strings.SplitN(targetSK, "::", 2)
		if len(parts) == 2 && strings.TrimSpace(parts[0]) != "" && strings.TrimSpace(parts[1]) != "" {
			prompt := formatSilentWatchPrompt(rule, projectName, events, anySensitive, allMatchedRules)
			payload := map[string]any{
				"id":         "wswatch-" + events[0].ID,
				"agent_id":   strings.TrimSpace(parts[0]),
				"session_id": strings.TrimSpace(parts[1]),
				"action":     "send",
				"text":       prompt,
			}
			if _, err := s.options.SessionSubmit(ctx, payload); err != nil {
				deliveryErr = err.Error()
				s.logger.Warn("workspace watch notification failed", "rule_id", rule.ID, "target", targetSK, "error", err)
			} else {
				delivered = true
			}
		}
	}

	s.mu.Lock()
	if rt, ok := s.runtimeState[rule.ID]; ok {
		rt.lastEventAt = nowStr
	}
	for i := range events {
		events[i].Delivered = delivered
		events[i].Error = deliveryErr
	}
	s.recentEvents = append(events, s.recentEvents...)
	if len(s.recentEvents) > maxRecentEvents {
		s.recentEvents = s.recentEvents[:maxRecentEvents]
	}
	s.mu.Unlock()

	if s.options.EventPub != nil {
		for _, ev := range events {
			_ = s.options.EventPub.Publish(ctx, "workspace.watch.event", map[string]any{
				"id":                 ev.ID,
				"rule_id":            ev.RuleID,
				"rule_name":          ev.RuleName,
				"path":               ev.Path,
				"relative_path":      ev.RelativePath,
				"event_type":         ev.EventType,
				"project_name":       ev.ProjectName,
				"sensitivity":        ev.Sensitivity,
				"hit_sensitivity":    ev.HitSensitivity,
				"matched_rules":      ev.MatchedRules,
				"target_session_key": ev.TargetSessionKey,
				"delivered":          ev.Delivered,
				"detected_at":        ev.DetectedAt,
			})
		}
	}
}

func formatSilentWatchPrompt(rule WatchRule, projectName string, events []FileEvent, anySensitive bool, matchedRules []string) string {
	lines := []string{
		fmt.Sprintf("【目录文件哨兵 · 静默变更事件】项目：%s（监听规则：%s）", nonEmptyStr(projectName, rule.Name, path.Base(rule.Path)), nonEmptyStr(rule.Name, rule.ID)),
	}
	if anySensitive {
		lines = append(lines, fmt.Sprintf("⚠️ 高敏命中（sensitivity: high）：命中规则 [%s] —— 如需进一步分析或派发子会话，请优先路由至走脱敏网关的 codex Agent。", strings.Join(matchedRules, ", ")))
	}
	type jsonEvent struct {
		Path           string   `json:"path"`
		RelativePath   string   `json:"relative_path"`
		EventType      string   `json:"event_type"`
		ProjectName    string   `json:"project_name"`
		Sensitivity    string   `json:"sensitivity"`
		HitSensitivity bool     `json:"hit_sensitivity"`
		MatchedRules   []string `json:"matched_rules,omitempty"`
	}
	payloadEvents := make([]jsonEvent, 0, len(events))
	for _, ev := range events {
		lines = append(lines, fmt.Sprintf("- [%s] %s（相对路径: %s，高敏: %v）", ev.EventType, ev.Path, ev.RelativePath, ev.HitSensitivity))
		payloadEvents = append(payloadEvents, jsonEvent{
			Path:           ev.Path,
			RelativePath:   ev.RelativePath,
			EventType:      ev.EventType,
			ProjectName:    ev.ProjectName,
			Sensitivity:    ev.Sensitivity,
			HitSensitivity: ev.HitSensitivity,
			MatchedRules:   ev.MatchedRules,
		})
	}
	if rawJSON, err := json.Marshal(payloadEvents); err == nil {
		lines = append(lines, "```json\n"+string(rawJSON)+"\n```")
	}
	lines = append(lines, "以上为静默文件变更事件，请按需纳入项目跟踪或调用 `aoa todos create` 静默建待办，无需额外打扰。")
	return strings.Join(lines, "\n")
}

func nonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// Matches reports whether this service owns the HTTP route.
func Matches(method, reqPath string) bool {
	clean := strings.TrimRight(reqPath, "/")
	if clean == BasePath {
		return method == http.MethodGet || method == http.MethodPost
	}
	if strings.HasPrefix(clean, BasePath+"/") {
		id := strings.TrimPrefix(clean, BasePath+"/")
		if id != "" && !strings.Contains(id, "/") {
			return method == http.MethodPatch || method == http.MethodDelete
		}
	}
	return false
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.options.Authorizer == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"detail": "Authentication is not configured"})
		return
	}
	if failure := s.options.Authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSON(w, failure.Status, map[string]string{"detail": failure.Detail})
		return
	}
	if !s.isPluginEnabled(r.Context()) {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusForbidden, map[string]any{
			"detail":    "插件已停用",
			"plugin_id": PluginID,
		})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	clean := strings.TrimRight(r.URL.Path, "/")
	if clean == BasePath {
		switch r.Method {
		case http.MethodGet:
			rules, defaultSK, events, err := s.List(r.Context())
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "读取目录哨兵配置失败"})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"items":               rules,
				"total":               len(rules),
				"default_session_key": defaultSK,
				"recent_events":       events,
			})
			return
		case http.MethodPost:
			var req AddRequest
			if err := decodeJSON(r, &req); err != nil {
				writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"detail": "请求参数格式无效"})
				return
			}
			rule, err := s.Add(r.Context(), req)
			if err != nil {
				status := http.StatusInternalServerError
				switch {
				case errors.Is(err, ErrWatchPathForbidden):
					status = http.StatusForbidden
				case errors.Is(err, ErrWatchPathRequired), errors.Is(err, ErrWatchPathInvalid), strings.Contains(err.Error(), "格式无效"), strings.Contains(err.Error(), "最多可配置"):
					status = http.StatusUnprocessableEntity
				}
				writeJSON(w, status, map[string]string{"detail": err.Error()})
				return
			}
			writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "item": rule})
			return
		}
	}
	if strings.HasPrefix(clean, BasePath+"/") {
		id := strings.TrimPrefix(clean, BasePath+"/")
		switch r.Method {
		case http.MethodPatch:
			var req UpdateRequest
			if err := decodeJSON(r, &req); err != nil {
				writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"detail": "请求参数格式无效"})
				return
			}
			rule, err := s.Update(r.Context(), id, req)
			if err != nil {
				status := http.StatusUnprocessableEntity
				switch {
				case errors.Is(err, ErrWatchNotFound):
					status = http.StatusNotFound
				case errors.Is(err, ErrWatchPathForbidden):
					status = http.StatusForbidden
				}
				writeJSON(w, status, map[string]string{"detail": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": rule})
			return
		case http.MethodDelete:
			removed, ok, err := s.Remove(r.Context(), id)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": err.Error()})
				return
			}
			if !ok {
				writeJSON(w, http.StatusNotFound, map[string]string{"detail": ErrWatchNotFound.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": true, "item": removed})
			return
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"detail": "Not Found"})
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, maxHTTPBodyBytes))
	if err != nil {
		return err
	}
	return json.Unmarshal(body, dst)
}

func writeJSON(w http.ResponseWriter, status int, val any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(val)
}
