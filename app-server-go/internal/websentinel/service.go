package websentinel

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/browser"
	"astrorder.dev/app-server/internal/imbridge"
	"astrorder.dev/app-server/internal/pluginhost"
	"astrorder.dev/app-server/internal/settingsapi"
	"github.com/coder/websocket"
)

var templateTokenRe = regexp.MustCompile(`\{\{\s*([a-zA-Z0-9_.-]+)\s*\}\}`)

// Service manages pairing tokens, browser extension event ingestion, downstream
// Agent/Bot/Todo/DynamicIsland/IM dispatch, and observability for Web Sentinel.
type Service struct {
	options  Options
	storage  *pluginhost.Storage
	logger   *slog.Logger
	redactor *browser.RedactionRegistry

	mu                sync.Mutex
	pluginEnabled     bool
	tokenHash         string
	tokenMeta         tokenMeta
	events            []EventRecord
	catalog           []WatchRuleCatalogEntry
	catalogUpdatedAt  string
	syncConfig        *SyncedConfig
	series            map[string]TrackedItem
	pendingCmds        []RemoteCommand
	cmdWaiters         map[string]*pendingCommandWaiter
	pollWaiters        []chan struct{}
	wsClients          map[*wsBridgeClient]struct{}
	wsSeq              uint64
	wsReadTimeout      time.Duration
	wsPingInterval     time.Duration
	wsPingTimeout      time.Duration
	lastWSDisconnected time.Time
	lastExtensionSeen  time.Time
	extensionTabs      []BrowserTabSummary
}

// NewService constructs the builtin Web Sentinel service.
func NewService(opts Options) *Service {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	st := pluginhost.NewStorage(opts.Store, "")
	s := &Service{
		options:       opts,
		storage:       st,
		logger:        logger,
		redactor:      browser.NewRedactionRegistry(),
		pluginEnabled: true,
		events:        []EventRecord{},
		catalog:       []WatchRuleCatalogEntry{},
		series:        map[string]TrackedItem{},
		cmdWaiters:    map[string]*pendingCommandWaiter{},
		wsClients:     map[*wsBridgeClient]struct{}{},
	}
	ctx := context.Background()
	if enabled, err := st.IsEnabled(ctx, PluginID, true); err == nil {
		s.pluginEnabled = enabled
	}
	s.loadPersisted(ctx)
	s.loadSeriesLocked(ctx)
	return s
}

// OnEnabledChanged reacts to plugin enable/disable toggles from Plugin Manager.
func (s *Service) OnEnabledChanged(_ context.Context, enabled bool) {
	s.mu.Lock()
	s.pluginEnabled = enabled
	s.mu.Unlock()
	if !enabled {
		s.closeAllWSClients(websocket.StatusNormalClosure, "plugin disabled")
	}
}

func (s *Service) isEnabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pluginEnabled
}

func (s *Service) loadPersisted(ctx context.Context) {
	if s.storage == nil {
		return
	}
	if kv, err := s.storage.GetKV(ctx, PluginID); err == nil && kv != nil {
		if raw, ok := kv[kvEventsKey]; ok && raw != nil {
			if encoded, err := json.Marshal(raw); err == nil {
				var list []EventRecord
				if json.Unmarshal(encoded, &list) == nil {
					if len(list) > maxPersistedEvents {
						list = list[:maxPersistedEvents]
					}
					s.events = list
				}
			}
		}
		if raw, ok := kv[kvCatalogKey]; ok && raw != nil {
			if rules, updatedAt, parsed := decodePersistedCatalog(raw); parsed {
				s.catalog = rules
				s.catalogUpdatedAt = updatedAt
			}
		}
		if raw, ok := kv[kvSyncConfigKey]; ok && raw != nil {
			if cfg, parsed := decodePersistedSyncConfig(raw); parsed {
				s.syncConfig = cfg
			}
		}
		if raw, ok := kv[kvTokenMetaKey]; ok && raw != nil {
			if encoded, err := json.Marshal(raw); err == nil {
				var meta tokenMeta
				if json.Unmarshal(encoded, &meta) == nil {
					s.tokenMeta = meta
				}
			}
		}
	}
	if secrets, err := s.storage.GetRawSecrets(ctx, PluginID); err == nil && secrets != nil {
		if hash := strings.TrimSpace(secrets[secretPairingHash]); hash != "" {
			s.tokenHash = hash
		}
	}
}

func (s *Service) persistEventsLocked(ctx context.Context) {
	if s.storage == nil {
		return
	}
	_, _ = s.storage.SetKV(ctx, PluginID, map[string]any{kvEventsKey: s.events}, false)
}

func generatePairingToken() (string, error) {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "wsnt_" + hex.EncodeToString(raw[:]), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return hex.EncodeToString(sum[:])
}

func maskToken(token string) string {
	trimmed := strings.TrimSpace(token)
	if len(trimmed) <= 14 {
		return "wsnt_••••"
	}
	return trimmed[:11] + "••••" + trimmed[len(trimmed)-4:]
}

func randomEventID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "wse_" + hex.EncodeToString(b[:])
}

// EnsureToken returns the existing pairing token or creates a new one if none is configured.
func (s *Service) EnsureToken(ctx context.Context) (string, tokenMeta, error) {
	s.mu.Lock()
	existingHash := s.tokenHash
	meta := s.tokenMeta
	s.mu.Unlock()

	if existingHash != "" && s.storage != nil {
		if secrets, err := s.storage.GetRawSecrets(ctx, PluginID); err == nil {
			if raw := strings.TrimSpace(secrets[secretPairingToken]); raw != "" {
				return raw, meta, nil
			}
		}
	}
	return s.RotateToken(ctx)
}

// RevealToken returns the currently active pairing token for authenticated Astrorder UI copy.
func (s *Service) RevealToken(ctx context.Context) (string, tokenMeta, bool, error) {
	s.mu.Lock()
	existingHash := s.tokenHash
	meta := s.tokenMeta
	s.mu.Unlock()
	if existingHash == "" || s.storage == nil {
		return "", tokenMeta{}, false, nil
	}
	secrets, err := s.storage.GetRawSecrets(ctx, PluginID)
	if err != nil {
		return "", tokenMeta{}, false, err
	}
	raw := strings.TrimSpace(secrets[secretPairingToken])
	if raw == "" {
		return "", tokenMeta{}, false, nil
	}
	return raw, meta, true, nil
}

// RotateToken generates a brand new pairing token and immediately invalidates any prior token.
func (s *Service) RotateToken(ctx context.Context) (string, tokenMeta, error) {
	token, err := generatePairingToken()
	if err != nil {
		return "", tokenMeta{}, fmt.Errorf("generate pairing token: %w", err)
	}
	digest := hashToken(token)
	meta := tokenMeta{
		Preview:   maskToken(token),
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if s.storage != nil {
		if err := s.storage.SetSecrets(ctx, PluginID, map[string]string{
			secretPairingToken: token,
			secretPairingHash:  digest,
		}); err != nil {
			return "", tokenMeta{}, err
		}
		_, _ = s.storage.SetKV(ctx, PluginID, map[string]any{kvTokenMetaKey: meta}, false)
	}
	s.mu.Lock()
	s.tokenHash = digest
	s.tokenMeta = meta
	s.mu.Unlock()
	s.closeAllWSClients(wsCloseUnauthorized, "token rotated")
	return token, meta, nil
}

// RevokeToken deletes the active pairing token so all paired extensions must re-pair.
func (s *Service) RevokeToken(ctx context.Context) error {
	if s.storage != nil {
		_ = s.storage.SetSecrets(ctx, PluginID, map[string]string{
			secretPairingToken: "",
			secretPairingHash:  "",
		})
		_, _ = s.storage.SetKV(ctx, PluginID, map[string]any{kvTokenMetaKey: nil}, false)
	}
	s.mu.Lock()
	s.tokenHash = ""
	s.tokenMeta = tokenMeta{}
	s.mu.Unlock()
	s.closeAllWSClients(wsCloseUnauthorized, "token revoked")
	return nil
}

// VerifyToken validates a candidate pairing token in constant time.
func (s *Service) VerifyToken(candidate string) bool {
	trimmed := strings.TrimSpace(candidate)
	if trimmed == "" {
		return false
	}
	s.mu.Lock()
	expected := s.tokenHash
	s.mu.Unlock()
	if expected == "" {
		return false
	}
	actual := hashToken(trimmed)
	return subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) == 1
}

// Overview returns status, pairing metadata, stats, and recent captured events.
func (s *Service) Overview(ctx context.Context) Overview {
	s.mu.Lock()
	enabled := s.pluginEnabled
	configured := s.tokenHash != ""
	meta := s.tokenMeta
	eventsCopy := append([]EventRecord(nil), s.events...)
	s.mu.Unlock()

	todayPrefix := time.Now().Format("2006-01-02")
	stats := Stats{TotalEvents: len(eventsCopy)}
	for _, ev := range eventsCopy {
		if len(ev.Timestamp) >= 10 && ev.Timestamp[:10] == todayPrefix {
			stats.TodayEvents++
		}
		if ev.AuthExpired || ev.Source == "auth_expired" {
			stats.AuthAlerts++
		}
		for _, act := range ev.Actions {
			if act.Status != "ok" {
				continue
			}
			switch act.Kind {
			case "agent":
				stats.AgentRuns++
			case "todo":
				stats.TodosCreated++
			case "im":
				stats.IMPushes++
			}
		}
	}

	distDir := s.resolveExtensionDistDir()
	zipReady := distDir != ""
	s.mu.Lock()
	staleWS := s.pruneStaleWSClientsLocked(time.Now())
	extOnline, extTransport, extLastSeen, extTabs := s.extensionStatusLocked()
	seriesCount := len(s.series)
	s.mu.Unlock()
	closeStaleWSClients(staleWS)

	var botInfo *PluginBotInfo
	if s.options.BotController != nil {
		if info, err := s.options.BotController.GetPluginBot(ctx, PluginID); err == nil {
			botInfo = info
		}
	}

	return Overview{
		PluginEnabled:         enabled,
		TokenConfigured:       configured,
		TokenPreview:          meta.Preview,
		TokenCreatedAt:        meta.CreatedAt,
		ServerURL:             strings.TrimRight(strings.TrimSpace(s.options.ServerURL), "/"),
		BridgeBasePath:        BridgePrefix,
		ExtensionUnpackedPath: distDir,
		ExtensionZipReady:     zipReady,
		ExtensionOnline:       extOnline,
		ExtensionTransport:    extTransport,
		ExtensionLastSeen:     extLastSeen,
		ExtensionTabs:         extTabs,
		TrackedSeriesCount:    seriesCount,
		Bot:                   botInfo,
		Stats:                 stats,
		RecentEvents:          eventsCopy,
	}
}

// ListEvents returns up to limit recent captured events.
func (s *Service) ListEvents(limit int) []EventRecord {
	if limit <= 0 || limit > maxPersistedEvents {
		limit = 50
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.events) <= limit {
		return append([]EventRecord(nil), s.events...)
	}
	return append([]EventRecord(nil), s.events[:limit]...)
}

// ClearEvents wipes the stored event history.
func (s *Service) ClearEvents(ctx context.Context) {
	s.mu.Lock()
	s.events = []EventRecord{}
	s.persistEventsLocked(ctx)
	s.mu.Unlock()
}

// SaveRuleCatalog validates, normalizes, and persists the synced watch-rule & drilldown catalog in KV (`catalog_v1`).
func (s *Service) SaveRuleCatalog(ctx context.Context, rules []WatchRuleCatalogEntry) error {
	if !s.isEnabled() {
		return ErrDisabled
	}
	now := time.Now().UTC().Format(time.RFC3339)
	normalized := normalizeCatalogEntries(rules, now)
	payload := persistedCatalog{
		Rules:     normalized,
		UpdatedAt: now,
	}
	if s.storage != nil {
		if _, err := s.storage.SetKV(ctx, PluginID, map[string]any{kvCatalogKey: payload}, false); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.catalog = cloneCatalogEntries(normalized)
	s.catalogUpdatedAt = now
	s.mu.Unlock()
	return nil
}

// ListRuleCatalog returns the synced watch-rule & drilldown catalog.
// If the catalog KV has not been populated yet, it gracefully synthesizes fallback entries
// from recent persisted `events_v1` unique rule_id/rule_name pairs so existing users
// immediately see active rules before the browser extension sends its first catalog sync.
func (s *Service) ListRuleCatalog(ctx context.Context) []WatchRuleCatalogEntry {
	s.mu.Lock()
	hasSynced := len(s.catalog) > 0 || s.catalogUpdatedAt != ""
	if hasSynced {
		out := cloneCatalogEntries(s.catalog)
		s.mu.Unlock()
		return out
	}
	eventsCopy := append([]EventRecord(nil), s.events...)
	s.mu.Unlock()

	// Double-check KV in case catalog_v1 or events_v1 was written out-of-band.
	if s.storage != nil {
		if kv, err := s.storage.GetKV(ctx, PluginID); err == nil && kv != nil {
			if raw, ok := kv[kvCatalogKey]; ok && raw != nil {
				if rules, updatedAt, parsed := decodePersistedCatalog(raw); parsed && (len(rules) > 0 || updatedAt != "") {
					s.mu.Lock()
					s.catalog = cloneCatalogEntries(rules)
					s.catalogUpdatedAt = updatedAt
					s.mu.Unlock()
					return cloneCatalogEntries(rules)
				}
			}
			if len(eventsCopy) == 0 {
				if raw, ok := kv[kvEventsKey]; ok && raw != nil {
					if encoded, err := json.Marshal(raw); err == nil {
						var list []EventRecord
						if json.Unmarshal(encoded, &list) == nil {
							eventsCopy = list
						}
					}
				}
			}
		}
	}

	return synthesizeCatalogFromEvents(eventsCopy)
}

func (s *Service) catalogLastUpdatedAt() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.catalogUpdatedAt
}

// GetSyncedConfig returns the stored portable extension config snapshot (or nil if never synced).
func (s *Service) GetSyncedConfig(ctx context.Context) *SyncedConfig {
	s.mu.Lock()
	if s.syncConfig != nil {
		out := cloneSyncedConfig(s.syncConfig)
		s.mu.Unlock()
		return out
	}
	s.mu.Unlock()

	if s.storage != nil {
		if kv, err := s.storage.GetKV(ctx, PluginID); err == nil && kv != nil {
			if raw, ok := kv[kvSyncConfigKey]; ok && raw != nil {
				if cfg, parsed := decodePersistedSyncConfig(raw); parsed {
					s.mu.Lock()
					s.syncConfig = cloneSyncedConfig(cfg)
					s.mu.Unlock()
					return cloneSyncedConfig(cfg)
				}
			}
		}
	}
	return nil
}

// SaveSyncedConfig validates, strips pairing/connection keys, checks base_revision (unless Force),
// and persists the portable extension config in plugin KV (`sync_config_v1`).
func (s *Service) SaveSyncedConfig(ctx context.Context, req SaveSyncedConfigRequest) (*SyncedConfig, error) {
	if !s.isEnabled() {
		return nil, ErrDisabled
	}
	rules, err := normalizeJSONArray(req.Rules)
	if err != nil {
		return nil, fmt.Errorf("%w: rules must be a JSON array", ErrInvalid)
	}
	scrapeTasks, err := normalizeJSONArray(req.ScrapeTasks)
	if err != nil {
		return nil, fmt.Errorf("%w: scrape_tasks must be a JSON array", ErrInvalid)
	}
	autoClickRules, err := normalizeJSONArray(req.AutoClickRules)
	if err != nil {
		return nil, fmt.Errorf("%w: auto_click_rules must be a JSON array", ErrInvalid)
	}
	settings := sanitizeSyncedSettings(req.Settings)

	// ponytail: s.mu spans SQLite SetKV so base_revision CAS is atomic across concurrent sync requests;
	// split into a dedicated syncMu if config sync ever competes with high-rate event ingestion.
	s.mu.Lock()
	defer s.mu.Unlock()

	var currentRev int64
	if s.syncConfig != nil {
		currentRev = s.syncConfig.Revision
	}
	if !req.Force && currentRev > 0 && req.BaseRevision != currentRev {
		return cloneSyncedConfig(s.syncConfig), ErrConfigConflict
	}

	next := &SyncedConfig{
		Revision:       currentRev + 1,
		UpdatedAt:      time.Now().UTC().Format(time.RFC3339),
		Settings:       settings,
		Rules:          rules,
		ScrapeTasks:    scrapeTasks,
		AutoClickRules: autoClickRules,
	}
	if s.storage != nil {
		if _, err := s.storage.SetKV(ctx, PluginID, map[string]any{kvSyncConfigKey: next}, false); err != nil {
			return nil, err
		}
	}
	s.syncConfig = cloneSyncedConfig(next)
	return cloneSyncedConfig(next), nil
}

func sanitizeSyncedSettings(in map[string]any) map[string]any {
	out := map[string]any{}
	if len(in) == 0 {
		return out
	}
	if encoded, err := json.Marshal(in); err == nil {
		_ = json.Unmarshal(encoded, &out)
	}
	for k := range out {
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "serverurl", "server_url", "pairingtoken", "pairing_token":
			delete(out, k)
		}
	}
	return out
}

func normalizeJSONArray(raw json.RawMessage) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return json.RawMessage("[]"), nil
	}
	if trimmed[0] != '[' || !json.Valid(trimmed) {
		return nil, ErrInvalid
	}
	var compacted bytes.Buffer
	if err := json.Compact(&compacted, trimmed); err != nil {
		return nil, ErrInvalid
	}
	return json.RawMessage(compacted.Bytes()), nil
}

func decodePersistedSyncConfig(raw any) (*SyncedConfig, bool) {
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil, false
	}
	var cfg SyncedConfig
	if json.Unmarshal(encoded, &cfg) != nil || cfg.Revision <= 0 {
		return nil, false
	}
	rules, err := normalizeJSONArray(cfg.Rules)
	if err != nil {
		rules = json.RawMessage("[]")
	}
	tasks, err := normalizeJSONArray(cfg.ScrapeTasks)
	if err != nil {
		tasks = json.RawMessage("[]")
	}
	autoClicks, err := normalizeJSONArray(cfg.AutoClickRules)
	if err != nil {
		autoClicks = json.RawMessage("[]")
	}
	cfg.Settings = sanitizeSyncedSettings(cfg.Settings)
	cfg.Rules = rules
	cfg.ScrapeTasks = tasks
	cfg.AutoClickRules = autoClicks
	cfg.UpdatedAt = strings.TrimSpace(cfg.UpdatedAt)
	return &cfg, true
}

func cloneSyncedConfig(cfg *SyncedConfig) *SyncedConfig {
	if cfg == nil {
		return nil
	}
	return &SyncedConfig{
		Revision:       cfg.Revision,
		UpdatedAt:      cfg.UpdatedAt,
		Settings:       sanitizeSyncedSettings(cfg.Settings),
		Rules:          append(json.RawMessage(nil), cfg.Rules...),
		ScrapeTasks:    append(json.RawMessage(nil), cfg.ScrapeTasks...),
		AutoClickRules: append(json.RawMessage(nil), cfg.AutoClickRules...),
	}
}

func decodePersistedCatalog(raw any) ([]WatchRuleCatalogEntry, string, bool) {
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil, "", false
	}
	var env persistedCatalog
	if json.Unmarshal(encoded, &env) == nil && (len(env.Rules) > 0 || strings.TrimSpace(env.UpdatedAt) != "") {
		updatedAt := strings.TrimSpace(env.UpdatedAt)
		return normalizeCatalogEntries(env.Rules, updatedAt), updatedAt, true
	}
	var bare []WatchRuleCatalogEntry
	if json.Unmarshal(encoded, &bare) == nil && len(bare) > 0 {
		return normalizeCatalogEntries(bare, ""), "", true
	}
	return nil, "", false
}

func synthesizeCatalogFromEvents(events []EventRecord) []WatchRuleCatalogEntry {
	out := make([]WatchRuleCatalogEntry, 0)
	if len(events) == 0 {
		return out
	}
	seenID := map[string]int{}
	seenName := map[string]int{}

	for _, ev := range events {
		rid := strings.TrimSpace(ev.RuleID)
		rname := strings.TrimSpace(ev.RuleName)
		if rid == "" && rname == "" {
			continue
		}

		existingIdx := -1
		if rid != "" {
			if idx, ok := seenID[strings.ToLower(rid)]; ok {
				existingIdx = idx
			}
		} else if rname != "" {
			if idx, ok := seenName[strings.ToLower(rname)]; ok {
				existingIdx = idx
			}
		}

		if existingIdx >= 0 {
			if out[existingIdx].TargetURL == "" && strings.TrimSpace(ev.PageURL) != "" {
				out[existingIdx].TargetURL = strings.TrimSpace(ev.PageURL)
			}
			continue
		}

		entryID := nonEmpty(rid, rname)
		entryName := nonEmpty(rname, rid)
		captureMode := "dom"
		if strings.EqualFold(strings.TrimSpace(ev.Source), "xhr") {
			captureMode = "xhr"
		} else if len(ev.Items) > 0 || len(ev.Diff.AddedItems) > 0 {
			captureMode = "list"
		}

		entry := WatchRuleCatalogEntry{
			ID:          entryID,
			Name:        entryName,
			Enabled:     true,
			TargetURL:   strings.TrimSpace(ev.PageURL),
			CaptureMode: captureMode,
			UpdatedAt:   strings.TrimSpace(ev.Timestamp),
		}
		if len(ev.Items) > 0 {
			seenSub := map[string]bool{}
			for _, it := range ev.Items {
				sid := strings.TrimSpace(it.SubtypeID)
				sname := strings.TrimSpace(it.SubtypeName)
				if sid == "" && sname == "" {
					continue
				}
				key := strings.ToLower(nonEmpty(sid, sname))
				if seenSub[key] {
					continue
				}
				seenSub[key] = true
				entry.Subtypes = append(entry.Subtypes, WatchDrilldownProfile{
					ID:      nonEmpty(sid, sname),
					Name:    nonEmpty(sname, sid),
					Actions: cloneActionTemplates(it.Actions),
				})
			}
		}

		idx := len(out)
		out = append(out, entry)
		seenID[strings.ToLower(entryID)] = idx
		if rname != "" {
			seenName[strings.ToLower(rname)] = idx
		}
	}
	return out
}

func normalizeCatalogEntries(rules []WatchRuleCatalogEntry, fallbackUpdatedAt string) []WatchRuleCatalogEntry {
	cleaned := make([]WatchRuleCatalogEntry, 0, len(rules))
	seen := map[string]int{}
	for _, r := range rules {
		id := strings.TrimSpace(r.ID)
		name := strings.TrimSpace(r.Name)
		if id == "" && name == "" {
			continue
		}
		if id == "" {
			id = name
		}
		if name == "" {
			name = id
		}
		entry := WatchRuleCatalogEntry{
			ID:                   id,
			Name:                 name,
			Enabled:              r.Enabled,
			URLPattern:           strings.TrimSpace(r.URLPattern),
			TargetURL:            strings.TrimSpace(r.TargetURL),
			CaptureMode:          strings.TrimSpace(r.CaptureMode),
			AuthRedirectPatterns: strings.TrimSpace(r.AuthRedirectPatterns),
			Subtypes:             cloneDrilldownProfiles(r.Subtypes),
			UpdatedAt:            nonEmpty(strings.TrimSpace(r.UpdatedAt), fallbackUpdatedAt),
		}
		key := strings.ToLower(id)
		if idx, exists := seen[key]; exists {
			cleaned[idx] = entry
		} else {
			seen[key] = len(cleaned)
			cleaned = append(cleaned, entry)
		}
	}
	return cleaned
}

func cloneCatalogEntries(in []WatchRuleCatalogEntry) []WatchRuleCatalogEntry {
	out := make([]WatchRuleCatalogEntry, 0, len(in))
	for _, r := range in {
		cp := r
		cp.Subtypes = cloneDrilldownProfiles(r.Subtypes)
		out = append(out, cp)
	}
	return out
}

func cloneDrilldownProfiles(in []WatchDrilldownProfile) []WatchDrilldownProfile {
	if len(in) == 0 {
		return nil
	}
	out := make([]WatchDrilldownProfile, 0, len(in))
	for _, p := range in {
		cp := WatchDrilldownProfile{
			ID:                  strings.TrimSpace(p.ID),
			Name:                strings.TrimSpace(p.Name),
			MatchURLPattern:     strings.TrimSpace(p.MatchURLPattern),
			MatchKeyword:        strings.TrimSpace(p.MatchKeyword),
			MatchField:          strings.TrimSpace(p.MatchField),
			MatchFieldPattern:   strings.TrimSpace(p.MatchFieldPattern),
			DetailMode:          strings.TrimSpace(p.DetailMode),
			LinkField:           strings.TrimSpace(p.LinkField),
			ClickTargetSelector: strings.TrimSpace(p.ClickTargetSelector),
			AutoExtractBody:     p.AutoExtractBody,
			Actions:             cloneActionTemplates(p.Actions),
		}
		if len(p.Fields) > 0 {
			cp.Fields = make([]DrilldownFieldSpec, len(p.Fields))
			for i, f := range p.Fields {
				cp.Fields[i] = DrilldownFieldSpec{
					Name:        strings.TrimSpace(f.Name),
					Selector:    strings.TrimSpace(f.Selector),
					ExtractType: strings.TrimSpace(f.ExtractType),
					AttrName:    strings.TrimSpace(f.AttrName),
				}
			}
		}
		out = append(out, cp)
	}
	return out
}

func cloneActionTemplates(in []SentinelActionTemplate) []SentinelActionTemplate {
	if len(in) == 0 {
		return nil
	}
	out := make([]SentinelActionTemplate, 0, len(in))
	for _, a := range in {
		cp := SentinelActionTemplate{
			ID:               strings.TrimSpace(a.ID),
			Label:            strings.TrimSpace(a.Label),
			Kind:             strings.TrimSpace(a.Kind),
			Style:            strings.TrimSpace(a.Style),
			HighRisk:         a.HighRisk,
			SupportsInput:    a.SupportsInput,
			RequiresInput:    a.RequiresInput,
			InputSelector:    strings.TrimSpace(a.InputSelector),
			DefaultInput:     a.DefaultInput,
			InputPlaceholder: strings.TrimSpace(a.InputPlaceholder),
		}
		if len(a.Steps) > 0 {
			cp.Steps = make([]ActionStep, len(a.Steps))
			for i, st := range a.Steps {
				cp.Steps[i] = ActionStep{
					Type:        strings.TrimSpace(st.Type),
					Selector:    strings.TrimSpace(st.Selector),
					FieldKey:    strings.TrimSpace(st.FieldKey),
					ValueFrom:   strings.TrimSpace(st.ValueFrom),
					StaticValue: st.StaticValue,
					MS:          st.MS,
					Optional:    st.Optional,
				}
			}
		}
		if a.APIReplay != nil {
			replay := &ActionAPIReplay{
				URL:          strings.TrimSpace(a.APIReplay.URL),
				Method:       strings.TrimSpace(a.APIReplay.Method),
				BodyTemplate: a.APIReplay.BodyTemplate,
			}
			if len(a.APIReplay.Headers) > 0 {
				replay.Headers = make(map[string]string, len(a.APIReplay.Headers))
				for k, v := range a.APIReplay.Headers {
					replay.Headers[k] = v
				}
			}
			cp.APIReplay = replay
		}
		out = append(out, cp)
	}
	return out
}

func cloneSentinelFormFields(in []SentinelFormField) []SentinelFormField {
	if len(in) == 0 {
		return nil
	}
	out := make([]SentinelFormField, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, f := range in {
		key := strings.TrimSpace(f.Key)
		if key == "" {
			key = strings.TrimSpace(f.Label)
		}
		if key == "" {
			continue
		}
		lk := strings.ToLower(key)
		if seen[lk] {
			continue
		}
		opts := make([]string, 0, len(f.Options))
		seenOpt := make(map[string]bool, len(f.Options))
		for _, rawOpt := range f.Options {
			o := strings.TrimSpace(rawOpt)
			if o == "" || seenOpt[o] {
				continue
			}
			seenOpt[o] = true
			opts = append(opts, o)
			if len(opts) >= 40 {
				break
			}
		}
		if len(opts) == 0 {
			continue
		}
		seen[lk] = true
		label := strings.TrimSpace(f.Label)
		if label == "" {
			label = key
		}
		kind := strings.TrimSpace(f.Kind)
		if kind == "" {
			kind = "select"
		}
		out = append(out, SentinelFormField{
			Key:          key,
			Label:        label,
			Kind:         kind,
			Selector:     strings.TrimSpace(f.Selector),
			Options:      opts,
			CurrentValue: strings.TrimSpace(f.CurrentValue),
			Required:     f.Required,
			Placeholder:  strings.TrimSpace(f.Placeholder),
		})
		if len(out) >= 16 {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func cloneIngestItemDetail(it IngestItemDetail) IngestItemDetail {
	cp := it
	if len(it.DetailFields) > 0 {
		cp.DetailFields = make(map[string]string, len(it.DetailFields))
		for k, v := range it.DetailFields {
			cp.DetailFields[k] = v
		}
	}
	cp.FormFields = cloneSentinelFormFields(it.FormFields)
	cp.Actions = cloneActionTemplates(it.Actions)
	return cp
}

func cleanStringSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ListTargets returns available Agents, Sessions, Bots, and IM Channels for the browser extension UI.
func (s *Service) ListTargets(ctx context.Context) TargetsResponse {
	resp := TargetsResponse{
		DefaultWorkspace: strings.TrimSpace(s.options.DefaultWorkspace),
		Agents:           []AgentTarget{},
		Sessions:         []SessionTarget{},
		Bots:             []BotTarget{},
		IMChannels:       []IMChannelTarget{},
	}

	if s.options.Store != nil {
		if agents, err := s.options.Store.ListAgents(ctx); err == nil {
			for _, a := range agents {
				id := strings.TrimSpace(stringField(a, "id"))
				if id == "" {
					continue
				}
				name := strings.TrimSpace(stringField(a, "name"))
				if name == "" {
					name = id
				}
				resp.Agents = append(resp.Agents, AgentTarget{
					ID:        id,
					Name:      name,
					Kind:      strings.TrimSpace(stringField(a, "kind")),
					Workspace: strings.TrimSpace(stringField(a, "workspace")),
				})
			}
		}
		if sessions, err := s.options.Store.ListSessions(ctx, ""); err == nil {
			sort.SliceStable(sessions, func(i, j int) bool {
				return stringField(sessions[i], "updated_at") > stringField(sessions[j], "updated_at")
			})
			for _, sess := range sessions {
				aid := strings.TrimSpace(stringField(sess, "agent_id"))
				sid := strings.TrimSpace(stringField(sess, "id"))
				if aid == "" || sid == "" {
					continue
				}
				if boolField(sess, "ephemeral") {
					continue
				}
				title := strings.TrimSpace(stringField(sess, "title"))
				if title == "" {
					title = sid
				}
				resp.Sessions = append(resp.Sessions, SessionTarget{
					Key:       aid + "::" + sid,
					AgentID:   aid,
					SessionID: sid,
					Title:     title,
					Workspace: strings.TrimSpace(stringField(sess, "workspace")),
					UpdatedAt: strings.TrimSpace(stringField(sess, "updated_at")),
				})
				if len(resp.Sessions) >= 60 {
					break
				}
			}
		}
	}

	if s.options.BotDispatcher != nil {
		if bots, err := s.options.BotDispatcher.ListBots(ctx); err == nil {
			resp.Bots = bots
		}
	}

	if s.options.IM != nil {
		for _, ch := range s.options.IM.ShareTargets(ctx) {
			resp.IMChannels = append(resp.IMChannels, IMChannelTarget{
				Channel:       ch.Channel,
				Label:         ch.Label,
				Ready:         ch.Ready,
				State:         ch.State,
				DefaultTarget: ch.DefaultTarget,
			})
		}
	}

	return resp
}

// RenderTemplate substitutes {{...}} variables safely from an incoming capture event.
func RenderTemplate(tmpl string, req IngestEventRequest) string {
	trimmed := strings.TrimSpace(tmpl)
	if trimmed == "" {
		return ""
	}
	vars := map[string]string{
		"rule.id":      strings.TrimSpace(req.RuleID),
		"rule.name":    nonEmpty(strings.TrimSpace(req.RuleName), "网页哨兵规则"),
		"page.url":     strings.TrimSpace(req.PageURL),
		"page.title":   nonEmpty(strings.TrimSpace(req.PageTitle), strings.TrimSpace(req.PageURL)),
		"source":       nonEmpty(strings.TrimSpace(req.Source), "dom"),
		"diff.summary": buildEventSummary(req),
		"diff.before":  strings.TrimSpace(req.Diff.Before),
		"diff.after":   strings.TrimSpace(req.Diff.After),
		"diff.added":   strings.Join(req.Diff.AddedItems, "\n- "),
		"diff.removed": strings.Join(req.Diff.RemovedItems, "\n- "),
		"raw_text":     strings.TrimSpace(req.RawText),
		"timestamp":    nonEmpty(strings.TrimSpace(req.Timestamp), time.Now().Format("2006-01-02 15:04:05")),
	}
	if len(req.Diff.AddedItems) > 0 {
		vars["diff.added"] = "- " + strings.Join(req.Diff.AddedItems, "\n- ")
	}
	if len(req.Diff.RemovedItems) > 0 {
		vars["diff.removed"] = "- " + strings.Join(req.Diff.RemovedItems, "\n- ")
	}
	if req.Diff.NumericDelta != nil {
		vars["diff.delta"] = strconv.FormatFloat(*req.Diff.NumericDelta, 'f', -1, 64)
	}
	if req.Diff.NumericBefore != nil {
		vars["diff.numeric_before"] = strconv.FormatFloat(*req.Diff.NumericBefore, 'f', -1, 64)
	}
	if req.Diff.NumericAfter != nil {
		vars["diff.numeric_after"] = strconv.FormatFloat(*req.Diff.NumericAfter, 'f', -1, 64)
	}
	for k, v := range req.Fields {
		vars["fields."+strings.TrimSpace(k)] = strings.TrimSpace(v)
	}

	return templateTokenRe.ReplaceAllStringFunc(trimmed, func(match string) string {
		sub := templateTokenRe.FindStringSubmatch(match)
		if len(sub) < 2 {
			return match
		}
		if val, ok := vars[sub[1]]; ok {
			return val
		}
		return ""
	})
}

func buildEventSummary(req IngestEventRequest) string {
	if s := strings.TrimSpace(req.Diff.Summary); s != "" {
		return s
	}
	if req.AuthExpired || req.Source == "auth_expired" {
		return fmt.Sprintf("检测到页面登录状态已过期，需要重新登录：%s", nonEmpty(req.PageTitle, req.PageURL))
	}
	if len(req.Diff.AddedItems) > 0 {
		preview := req.Diff.AddedItems[0]
		if len(req.Diff.AddedItems) == 1 {
			return fmt.Sprintf("新增 1 项：%s", truncateRunes(preview, 80))
		}
		return fmt.Sprintf("新增 %d 项：%s 等", len(req.Diff.AddedItems), truncateRunes(preview, 60))
	}
	if len(req.Items) > 0 {
		preview := nonEmpty(req.Items[0].Title, req.Items[0].Summary)
		if preview != "" {
			if len(req.Items) == 1 {
				return fmt.Sprintf("新增 1 项：%s", truncateRunes(preview, 80))
			}
			return fmt.Sprintf("新增 %d 项：%s 等", len(req.Items), truncateRunes(preview, 60))
		}
	}
	if req.Diff.NumericBefore != nil && req.Diff.NumericAfter != nil {
		return fmt.Sprintf("数值由 %g 变为 %g", *req.Diff.NumericBefore, *req.Diff.NumericAfter)
	}
	if strings.TrimSpace(req.Diff.After) != "" {
		return truncateRunes(strings.TrimSpace(req.Diff.After), 120)
	}
	if strings.TrimSpace(req.RawText) != "" {
		return truncateRunes(strings.TrimSpace(req.RawText), 120)
	}
	return fmt.Sprintf("捕获到网页变动（%s）", nonEmpty(req.PageTitle, req.PageURL))
}

func buildDefaultAgentPrompt(req IngestEventRequest) string {
	var b strings.Builder
	ruleName := nonEmpty(strings.TrimSpace(req.RuleName), "网页哨兵捕获")
	b.WriteString(fmt.Sprintf("【网页哨兵 · %s】\n", ruleName))
	if req.PageTitle != "" {
		b.WriteString(fmt.Sprintf("- 页面标题：%s\n", req.PageTitle))
	}
	if req.PageURL != "" {
		b.WriteString(fmt.Sprintf("- 页面地址：%s\n", req.PageURL))
	}
	b.WriteString(fmt.Sprintf("- 变更摘要：%s\n", buildEventSummary(req)))
	if len(req.Diff.AddedItems) > 0 {
		b.WriteString("\n新增条目：\n")
		for _, item := range req.Diff.AddedItems {
			b.WriteString("- " + item + "\n")
		}
	}
	if len(req.Diff.RemovedItems) > 0 {
		b.WriteString("\n移除条目：\n")
		for _, item := range req.Diff.RemovedItems {
			b.WriteString("- " + item + "\n")
		}
	}
	if len(req.Fields) > 0 {
		b.WriteString("\n提取字段：\n")
		keys := make([]string, 0, len(req.Fields))
		for k := range req.Fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			b.WriteString(fmt.Sprintf("- %s：%s\n", k, req.Fields[k]))
		}
	}
	if strings.TrimSpace(req.RawText) != "" {
		b.WriteString("\n捕获内容摘录：\n")
		b.WriteString(truncateRunes(strings.TrimSpace(req.RawText), 3000))
		b.WriteString("\n")
	}
	b.WriteString("\n请帮我梳理重点、判断优先级并给出处理建议。")
	return b.String()
}

// IngestEvent processes a captured browser event and runs all configured Astrorder actions.
func (s *Service) IngestEvent(ctx context.Context, req IngestEventRequest) (EventRecord, error) {
	if !s.isEnabled() {
		return EventRecord{}, ErrDisabled
	}

	now := time.Now().UTC().Format(time.RFC3339)
	if strings.TrimSpace(req.Timestamp) == "" {
		req.Timestamp = now
	}
	if strings.TrimSpace(req.Source) == "" {
		if req.AuthExpired {
			req.Source = "auth_expired"
		} else {
			req.Source = "dom"
		}
	}

	// Enforce global privacy redaction (builtin PII/secrets + custom terms + vault secrets + site policy)
	// before persisting event records, saving screenshots/datasets, or dispatching to Agent/Todo/IM.
	red := s.newRedactor(ctx, "websentinel:event:"+strings.TrimSpace(req.RuleID), req.PageURL, req.PageTitle, "websentinel.event", "page_content")
	req = redactIngestRequest(red, req)

	ruleName := nonEmpty(strings.TrimSpace(req.RuleName), "网页哨兵")
	summary := buildEventSummary(req)

	record := EventRecord{
		ID:          randomEventID(),
		RuleID:      strings.TrimSpace(req.RuleID),
		RuleName:    ruleName,
		Source:      strings.TrimSpace(req.Source),
		PageURL:     strings.TrimSpace(req.PageURL),
		PageTitle:   strings.TrimSpace(req.PageTitle),
		Summary:     summary,
		Diff:        req.Diff,
		Fields:      req.Fields,
		ScrapeRows:    req.ScrapeRows,
		ScrapePages:   req.ScrapePages,
		DetailRefresh: req.DetailRefresh,
		AuthExpired:   req.AuthExpired || req.Source == "auth_expired",
		Actions:     []ActionOutcome{},
		Timestamp:   req.Timestamp,
	}

	// 1. Optional screenshot persistence into Astrorder attachments
	if attID, shotURL := s.saveBase64Screenshot(ctx, req.ScreenshotBase64, fmt.Sprintf("web-sentinel-%s", record.ID)); attID != "" || shotURL != "" {
		record.AttachmentID = attID
		record.ScreenshotURL = shotURL
	}

	// 1a. Process granular per-item drilldown details & persist optional per-item screenshots
	if len(req.Items) > 0 {
		cleanItems := make([]IngestItemDetail, 0, len(req.Items))
		for idx, it := range req.Items {
			clean := cloneIngestItemDetail(it)
			clean.ItemID = strings.TrimSpace(clean.ItemID)
			clean.Title = strings.TrimSpace(clean.Title)
			clean.Summary = strings.TrimSpace(clean.Summary)
			clean.DetailURL = strings.TrimSpace(clean.DetailURL)
			clean.SubtypeID = strings.TrimSpace(clean.SubtypeID)
			clean.SubtypeName = strings.TrimSpace(clean.SubtypeName)
			clean.DetailBody = strings.TrimSpace(clean.DetailBody)
			clean.DetailDiagnostic = strings.TrimSpace(clean.DetailDiagnostic)
			clean.ScreenshotURL = strings.TrimSpace(clean.ScreenshotURL)
			if rawShot := strings.TrimSpace(it.ScreenshotBase64); rawShot != "" {
				if _, shotURL := s.saveBase64Screenshot(ctx, rawShot, fmt.Sprintf("web-sentinel-%s-item-%d", record.ID, idx+1)); shotURL != "" {
					clean.ScreenshotURL = shotURL
				}
			}
			clean.ScreenshotBase64 = ""
			cleanItems = append(cleanItems, clean)
		}
		record.Items = cleanItems
	}
	removedItemIDs := cleanStringSlice(req.RemovedItemIDs)
	removedItemTitles := cleanStringSlice(req.RemovedItemTitles)
	activeItemIDs := cleanStringSlice(req.ActiveItemIDs)
	activeItemTitles := cleanStringSlice(req.ActiveItemTitles)

	// Lightweight level-triggered reconciliation sync: forward authoritative active-set to EventHub
	// without executing user actions or polluting the event history ring buffer.
	if req.ReconcileOnly && !req.AuthExpired {
		if s.options.EventPub != nil {
			if removedItemIDs == nil {
				removedItemIDs = []string{}
			}
			if removedItemTitles == nil {
				removedItemTitles = []string{}
			}
			if activeItemIDs == nil {
				activeItemIDs = []string{}
			}
			if activeItemTitles == nil {
				activeItemTitles = []string{}
			}
			_ = s.options.EventPub.Publish(ctx, "web_sentinel.event", map[string]any{
				"id":                  record.ID,
				"event_id":            record.ID,
				"rule_id":             record.RuleID,
				"rule_name":           record.RuleName,
				"title":               record.RuleName,
				"source":              record.Source,
				"page_url":            record.PageURL,
				"page_title":          record.PageTitle,
				"reconcile_only":      true,
				"removed_item_ids":    removedItemIDs,
				"removed_item_titles": removedItemTitles,
				"active_snapshot":     req.ActiveSnapshot,
				"active_item_ids":     activeItemIDs,
				"active_item_titles":  activeItemTitles,
				"timestamp":           record.Timestamp,
			})
		}
		return record, nil
	}

	// 1b. Optional scraped structured dataset attachment (JSON / CSV / Markdown)
	if rawData := req.DataFileContent; strings.TrimSpace(rawData) != "" && s.options.AttachmentSaver != nil {
		dataBytes := []byte(rawData)
		if len(dataBytes) <= maxScreenshotBytes {
			mediaType := strings.TrimSpace(req.DataFileType)
			if mediaType == "" {
				mediaType = "application/json"
			}
			fileName := strings.TrimSpace(req.DataFileName)
			if fileName == "" {
				ext := ".json"
				if mediaType == "text/csv" {
					ext = ".csv"
				} else if mediaType == "text/markdown" {
					ext = ".md"
				}
				fileName = fmt.Sprintf("web-sentinel-scrape-%s%s", record.ID, ext)
			}
			if saved, saveErr := s.options.AttachmentSaver(ctx, fileName, mediaType, dataBytes); saveErr == nil && saved != nil {
				record.DataFileID = stringField(saved, "id")
				record.DataFileName = nonEmpty(stringField(saved, "name"), fileName)
				record.DataFileURL = stringField(saved, "url")
			} else if saveErr != nil {
				s.logger.Warn("web-sentinel failed to save scraped dataset attachment", "error", saveErr)
			}
		}
	}

	var triggeredSessionKey string
	var triggeredAgentID string
	var triggeredSessionID string

	// 2. Execute Agent / Bot action first so Dynamic Island can deep-link into the session if created
	if req.Actions.Agent != nil && req.Actions.Agent.Enabled {
		outcome := s.executeAgentAction(ctx, req, record)
		record.Actions = append(record.Actions, outcome)
		if outcome.Status == "ok" && outcome.SessionKey != "" {
			triggeredSessionKey = outcome.SessionKey
			if parts := strings.SplitN(triggeredSessionKey, "::", 2); len(parts) == 2 {
				triggeredAgentID = parts[0]
				triggeredSessionID = parts[1]
			}
		}
	}

	// 3. Execute Personal Todo action ("待我决策")
	if req.Actions.Todo != nil && req.Actions.Todo.Enabled {
		outcome := s.executeTodoAction(ctx, req, record)
		record.Actions = append(record.Actions, outcome)
	}

	// 3b. Optional default Office Command Center auto-routing (silent triage for OA approval events)
	if !req.DetailRefresh {
		if hubOutcome := s.maybeRouteToOfficeHub(ctx, req, record, triggeredSessionKey); hubOutcome != nil {
			record.Actions = append(record.Actions, *hubOutcome)
			if triggeredSessionKey == "" && hubOutcome.Status == "ok" && hubOutcome.SessionKey != "" {
				triggeredSessionKey = hubOutcome.SessionKey
				if parts := strings.SplitN(triggeredSessionKey, "::", 2); len(parts) == 2 {
					triggeredAgentID = parts[0]
					triggeredSessionID = parts[1]
				}
			}
		}
	}

	// 4. Execute Dynamic Island / Desktop Notification action
	if req.Actions.DynamicIsland != nil && req.Actions.DynamicIsland.Enabled {
		outcome := s.executeDynamicIslandAction(ctx, req, record, triggeredAgentID, triggeredSessionID)
		record.Actions = append(record.Actions, outcome)
	}

	// 5. Execute IM Bridge action (WeChat / DingTalk / Telegram)
	if req.Actions.IM != nil && req.Actions.IM.Enabled {
		outcome := s.executeIMAction(ctx, req, record)
		record.Actions = append(record.Actions, outcome)
	}

	// 6. Persist into ring buffer & notify Astrorder UI via EventHub
	red.RecordAudit(ctx, PluginID, "网页哨兵事件")
	s.mu.Lock()
	s.events = append([]EventRecord{record}, s.events...)
	if len(s.events) > maxPersistedEvents {
		s.events = s.events[:maxPersistedEvents]
	}
	s.persistEventsLocked(ctx)
	s.mu.Unlock()

	if s.options.EventPub != nil {
		itemsForEvent := record.Items
		if itemsForEvent == nil {
			itemsForEvent = []IngestItemDetail{}
		}
		fieldsForEvent := record.Fields
		if fieldsForEvent == nil {
			fieldsForEvent = map[string]string{}
		}
		if removedItemIDs == nil {
			removedItemIDs = []string{}
		}
		if removedItemTitles == nil {
			removedItemTitles = []string{}
		}
		if activeItemIDs == nil {
			activeItemIDs = []string{}
		}
		if activeItemTitles == nil {
			activeItemTitles = []string{}
		}
		_ = s.options.EventPub.Publish(ctx, "web_sentinel.event", map[string]any{
			"id":                  record.ID,
			"event_id":            record.ID,
			"rule_id":             record.RuleID,
			"rule_name":           record.RuleName,
			"title":               record.RuleName,
			"source":              record.Source,
			"page_url":            record.PageURL,
			"page_title":          record.PageTitle,
			"summary":             record.Summary,
			"diff":                record.Diff,
			"fields":              fieldsForEvent,
			"items":               itemsForEvent,
			"detail_refresh":      record.DetailRefresh,
			"removed_item_ids":    removedItemIDs,
			"removed_item_titles": removedItemTitles,
			"active_snapshot":     req.ActiveSnapshot,
			"active_item_ids":     activeItemIDs,
			"active_item_titles":  activeItemTitles,
			"auth_expired":        record.AuthExpired,
			"screenshot_url":      record.ScreenshotURL,
			"timestamp":           record.Timestamp,
		})
	}

	return record, nil
}

func (s *Service) saveBase64Screenshot(ctx context.Context, rawShot, namePrefix string) (string, string) {
	trimmed := strings.TrimSpace(rawShot)
	if trimmed == "" || s.options.AttachmentSaver == nil {
		return "", ""
	}
	imgBytes, mediaType, err := decodeBase64Image(trimmed)
	if err != nil || len(imgBytes) == 0 {
		if err != nil {
			s.logger.Warn("web-sentinel failed to decode screenshot", "prefix", namePrefix, "error", err)
		}
		return "", ""
	}
	ext := ".png"
	switch mediaType {
	case "image/jpeg":
		ext = ".jpg"
	case "image/webp":
		ext = ".webp"
	}
	fileName := namePrefix + ext
	saved, saveErr := s.options.AttachmentSaver(ctx, fileName, mediaType, imgBytes)
	if saveErr != nil {
		s.logger.Warn("web-sentinel failed to save screenshot attachment", "file", fileName, "error", saveErr)
		return "", ""
	}
	if saved == nil {
		return "", ""
	}
	return stringField(saved, "id"), stringField(saved, "url")
}

func (s *Service) executeAgentAction(ctx context.Context, req IngestEventRequest, rec EventRecord) ActionOutcome {
	spec := req.Actions.Agent
	red := s.newRedactor(ctx, nonEmpty(strings.TrimSpace(spec.SessionKey), "websentinel:agent"), rec.PageURL, rec.PageTitle, "websentinel.agent", "page_content")
	prompt := RenderTemplate(spec.PromptTemplate, req)
	if prompt == "" {
		prompt = buildDefaultAgentPrompt(req)
	}
	prompt = red.Text(prompt)
	defer red.RecordAudit(ctx, nonEmpty(strings.TrimSpace(spec.AgentID), PluginID), "网页哨兵 Agent 派发")
	mode := strings.ToLower(strings.TrimSpace(spec.Mode))
	if mode == "" {
		if strings.TrimSpace(spec.Bot) != "" {
			mode = "bot"
		} else if strings.TrimSpace(spec.SessionKey) != "" {
			mode = "existing"
		} else {
			mode = "new_session"
		}
	}

	switch mode {
	case "bot":
		if s.options.BotDispatcher == nil {
			return ActionOutcome{Kind: "agent", Status: "error", Error: "Bot 调度服务未配置"}
		}
		botRef := strings.TrimSpace(spec.Bot)
		if botRef == "" {
			return ActionOutcome{Kind: "agent", Status: "error", Error: "未指定目标 Bot"}
		}
		title := RenderTemplate(spec.SessionTitle, req)
		if title == "" {
			title = fmt.Sprintf("[哨兵] %s", truncateRunes(rec.RuleName, 28))
		}
		if spec.AttachScreenshot && rec.ScreenshotURL != "" {
			prompt += fmt.Sprintf("\n\n（已附带网页截图附件：%s）", rec.ScreenshotURL)
		}
		if rec.DataFileURL != "" {
			prompt += fmt.Sprintf("\n\n（完整采集数据文件 `%s` 已存档：%s）", rec.DataFileName, rec.DataFileURL)
		}
		res, err := s.options.BotDispatcher.DispatchBot(ctx, botRef, prompt, title)
		if err != nil {
			return ActionOutcome{Kind: "agent", Status: "error", Error: err.Error()}
		}
		return ActionOutcome{
			Kind:         "agent",
			Status:       "ok",
			Detail:       fmt.Sprintf("已派单给 Bot「%s」", nonEmpty(res.BotName, botRef)),
			SessionKey:   res.SessionKey,
			AttachmentID: rec.AttachmentID,
		}

	case "new_session":
		if s.options.SessionSpawner == nil {
			return ActionOutcome{Kind: "agent", Status: "error", Error: "新建会话服务未配置"}
		}
		agentID := strings.TrimSpace(spec.AgentID)
		if agentID == "" {
			return ActionOutcome{Kind: "agent", Status: "error", Error: "未指定目标 Agent"}
		}
		workspace := strings.TrimSpace(spec.Workspace)
		if workspace == "" {
			workspace = strings.TrimSpace(s.options.DefaultWorkspace)
		}
		title := RenderTemplate(spec.SessionTitle, req)
		if title == "" {
			title = fmt.Sprintf("[哨兵] %s", truncateRunes(rec.RuleName, 28))
		}
		if spec.AttachScreenshot && rec.ScreenshotURL != "" {
			prompt += fmt.Sprintf("\n\n（已附带网页截图附件：%s）", rec.ScreenshotURL)
		}
		if rec.DataFileURL != "" {
			prompt += fmt.Sprintf("\n\n（完整采集数据文件 `%s` 已存档：%s）", rec.DataFileName, rec.DataFileURL)
		}
		res, err := s.options.SessionSpawner(ctx, SpawnSessionRequest{
			OperationID: "wsnt-" + rec.ID,
			AgentID:     agentID,
			Title:       title,
			Workspace:   workspace,
			Prompt:      prompt,
		})
		if err != nil {
			return ActionOutcome{Kind: "agent", Status: "error", Error: err.Error()}
		}
		return ActionOutcome{
			Kind:         "agent",
			Status:       "ok",
			Detail:       fmt.Sprintf("已新建 %s 会话并发送任务", agentID),
			SessionKey:   res.SessionKey,
			AttachmentID: rec.AttachmentID,
		}

	default: // "existing"
		if s.options.SessionSubmit == nil {
			return ActionOutcome{Kind: "agent", Status: "error", Error: "会话提交服务未配置"}
		}
		parts := strings.SplitN(strings.TrimSpace(spec.SessionKey), "::", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
			return ActionOutcome{Kind: "agent", Status: "error", Error: "目标会话格式无效（需 agent_id::session_id）"}
		}
		payload := map[string]any{
			"id":         "wsnt-" + rec.ID,
			"agent_id":   strings.TrimSpace(parts[0]),
			"session_id": strings.TrimSpace(parts[1]),
			"action":     "send",
			"text":       prompt,
		}
		attachIDs := []any{}
		if spec.AttachScreenshot && rec.AttachmentID != "" {
			attachIDs = append(attachIDs, rec.AttachmentID)
		}
		if rec.DataFileID != "" {
			attachIDs = append(attachIDs, rec.DataFileID)
		}
		if len(attachIDs) > 0 {
			payload["attachment_ids"] = attachIDs
		}
		if _, err := s.options.SessionSubmit(ctx, payload); err != nil {
			return ActionOutcome{Kind: "agent", Status: "error", Error: err.Error()}
		}
		return ActionOutcome{
			Kind:         "agent",
			Status:       "ok",
			Detail:       fmt.Sprintf("已发送至会话 %s", strings.TrimSpace(spec.SessionKey)),
			SessionKey:   strings.TrimSpace(spec.SessionKey),
			AttachmentID: rec.AttachmentID,
		}
	}
}

func (s *Service) executeTodoAction(ctx context.Context, req IngestEventRequest, rec EventRecord) ActionOutcome {
	spec := req.Actions.Todo
	if s.options.TodoCreator == nil {
		return ActionOutcome{Kind: "todo", Status: "error", Error: "个人待办服务未配置"}
	}
	title := RenderTemplate(spec.TitleTemplate, req)
	if title == "" {
		title = fmt.Sprintf("[%s] %s", rec.RuleName, truncateRunes(rec.Summary, 64))
	}
	noteLines := []string{}
	if rec.PageURL != "" {
		noteLines = append(noteLines, "来源页面："+rec.PageURL)
	}
	if rec.Summary != "" {
		noteLines = append(noteLines, "摘要："+rec.Summary)
	}
	if len(rec.Diff.AddedItems) > 0 {
		noteLines = append(noteLines, "新增：\n- "+strings.Join(rec.Diff.AddedItems, "\n- "))
	}
	dueDate := ""
	if spec.DueToday {
		dueDate = time.Now().Format("2006-01-02")
	}
	created, err := s.options.TodoCreator(ctx, settingsapi.OfficeTodoItem{
		Text:       title,
		Priority:   nonEmpty(strings.TrimSpace(spec.Priority), "high"),
		DueDate:    dueDate,
		Owner:      strings.TrimSpace(spec.Owner),
		ProjectKey: nonEmpty(strings.TrimSpace(spec.ProjectKey), "web-sentinel"),
		Note:       strings.Join(noteLines, "\n"),
	})
	if err != nil {
		return ActionOutcome{Kind: "todo", Status: "error", Error: err.Error()}
	}
	if s.options.EventPub != nil {
		_ = s.options.EventPub.Publish(ctx, "todos.changed", map[string]any{
			"todo_id": created.ID,
			"source":  PluginID,
		})
	}
	return ActionOutcome{
		Kind:   "todo",
		Status: "ok",
		Detail: fmt.Sprintf("已写入「待我决策」个人待办：%s", truncateRunes(created.Text, 48)),
		TodoID: created.ID,
	}
}

func (s *Service) executeDynamicIslandAction(ctx context.Context, req IngestEventRequest, rec EventRecord, agentID, sessionID string) ActionOutcome {
	spec := req.Actions.DynamicIsland
	if s.options.EventPub == nil {
		return ActionOutcome{Kind: "dynamic_island", Status: "error", Error: "事件总线未配置"}
	}
	kind := strings.TrimSpace(spec.Kind)
	switch kind {
	case "approval_pending", "task_completed", "task_failed":
	default:
		if rec.AuthExpired {
			kind = "task_failed"
		} else if rec.Source == "clip" || rec.Source == "scrape" {
			kind = "task_completed"
		} else {
			kind = "approval_pending"
		}
	}
	title := RenderTemplate(spec.TitleTemplate, req)
	if title == "" {
		if rec.AuthExpired {
			title = fmt.Sprintf("网页哨兵 · 登录态已过期（%s）", rec.RuleName)
		} else {
			title = fmt.Sprintf("网页哨兵 · %s", rec.RuleName)
		}
	}
	msg := RenderTemplate(spec.MessageTemplate, req)
	if msg == "" {
		msg = rec.Summary
	}
	targetPath := fmt.Sprintf("%s?tab=events&event=%s", PagePath, rec.ID)
	noticeAgent := PluginID
	noticeSession := rec.ID
	if agentID != "" && sessionID != "" {
		noticeAgent = agentID
		noticeSession = sessionID
		targetPath = fmt.Sprintf("/chat/%s?agent_id=%s", sessionID, agentID)
	}
	// Web Sentinel has its own explicit IM action toggle (Actions.IM.Enabled).
	// Dynamic Island notifications must NEVER leak into IM Bridge's global
	// proactive notification forwarder when the user disabled IM notifications.
	err := s.options.EventPub.Publish(ctx, "notification.created", map[string]any{
		"key":             "web-sentinel:" + rec.ID,
		"kind":            kind,
		"title":           title,
		"message":         msg,
		"agent_id":        noticeAgent,
		"session_id":      noticeSession,
		"target_path":     targetPath,
		"skip_im_forward": true,
		"created_at":      time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return ActionOutcome{Kind: "dynamic_island", Status: "error", Error: err.Error()}
	}
	return ActionOutcome{
		Kind:   "dynamic_island",
		Status: "ok",
		Detail: "已推送灵动岛与桌面通知",
	}
}

func (s *Service) executeIMAction(ctx context.Context, req IngestEventRequest, rec EventRecord) ActionOutcome {
	spec := req.Actions.IM
	if s.options.IM == nil {
		return ActionOutcome{Kind: "im", Status: "error", Error: "消息通道（im-bridge）未启用或未配置"}
	}
	red := s.newRedactor(ctx, "websentinel:im", rec.PageURL, rec.PageTitle, "websentinel.im", "page_content")
	msg := RenderTemplate(spec.MessageTemplate, req)
	if msg == "" {
		lines := []string{
			fmt.Sprintf("【网页哨兵 · %s】", rec.RuleName),
			rec.Summary,
		}
		if len(rec.Diff.AddedItems) > 0 {
			lines = append(lines, "新增：\n- "+strings.Join(rec.Diff.AddedItems, "\n- "))
		}
		if rec.PageURL != "" {
			lines = append(lines, "直达链接："+rec.PageURL)
		}
		msg = strings.Join(lines, "\n")
	}
	msg = red.Text(msg)
	defer red.RecordAudit(ctx, PluginID, "网页哨兵 IM 推送")

	res, err := s.options.IM.Send(ctx, imbridge.SendRequest{
		Channel:     strings.TrimSpace(spec.Channel),
		Target:      strings.TrimSpace(spec.Target),
		Kind:        imbridge.SendKindText,
		Text:        msg,
		QueueOnMiss: true,
	})
	if err != nil {
		s.logger.Warn("web-sentinel im text send failed", "rule", rec.RuleName, "channel", spec.Channel, "error", err)
		return ActionOutcome{Kind: "im", Status: "error", Error: err.Error()}
	}

	var okChannels, queuedChannels, failedReasons []string
	needsWeChatPing := false
	if res != nil {
		for _, d := range res.Deliveries {
			chName := nonEmpty(strings.TrimSpace(d.Channel), strings.TrimSpace(spec.Channel), "IM")
			if d.OK {
				okChannels = append(okChannels, chName)
			} else if d.Queued {
				queuedChannels = append(queuedChannels, chName)
				if d.NeedsWeChatPing {
					needsWeChatPing = true
				}
			} else {
				if d.NeedsWeChatPing {
					needsWeChatPing = true
				}
				reason := nonEmpty(strings.TrimSpace(d.Error), strings.TrimSpace(d.Message), "投递失败")
				failedReasons = append(failedReasons, fmt.Sprintf("%s: %s", chName, reason))
			}
		}
	}

	// If no channel actually delivered immediately (e.g. WeChat context_token expired & queued, or API rejected),
	// never report a false "已推送到 wechat"! Surface the exact status and recovery hint clearly.
	if len(okChannels) == 0 {
		if len(queuedChannels) > 0 {
			// Also enqueue screenshot so both text & image flush together when user pings the WeChat bot
			if spec.SendScreenshot && strings.TrimSpace(req.ScreenshotBase64) != "" {
				_, _ = s.options.IM.Send(ctx, imbridge.SendRequest{
					Channel:     strings.TrimSpace(spec.Channel),
					Target:      strings.TrimSpace(spec.Target),
					Kind:        imbridge.SendKindImage,
					DataBase64:  strings.TrimSpace(req.ScreenshotBase64),
					FileName:    fmt.Sprintf("web-sentinel-%s.png", rec.ID),
					QueueOnMiss: true,
				})
			}
			hint := "微信会话上下文已过期（已暂存待发队列）：请在微信给机器人发任意一条消息激活后自动补发"
			if !needsWeChatPing && res != nil && strings.TrimSpace(res.Hint) != "" {
				hint = strings.TrimSpace(res.Hint)
			}
			s.logger.Warn("web-sentinel im push queued (not delivered immediately)", "rule", rec.RuleName, "channels", queuedChannels, "hint", hint)
			return ActionOutcome{
				Kind:         "im",
				Status:       "error",
				Error:        hint,
				AttachmentID: rec.AttachmentID,
			}
		}
		errDetail := strings.Join(failedReasons, "；")
		if errDetail == "" && res != nil {
			errDetail = strings.TrimSpace(res.Hint)
		}
		if errDetail == "" {
			errDetail = "IM 通道未返回成功投递回执"
		}
		s.logger.Warn("web-sentinel im push failed", "rule", rec.RuleName, "detail", errDetail)
		return ActionOutcome{
			Kind:         "im",
			Status:       "error",
			Error:        errDetail,
			AttachmentID: rec.AttachmentID,
		}
	}

	targetDesc := strings.Join(okChannels, ", ")
	detail := fmt.Sprintf("已推送到 %s", targetDesc)
	if len(failedReasons) > 0 {
		detail += "（部分通道失败：" + strings.Join(failedReasons, "；") + "）"
	}
	if spec.SendScreenshot && strings.TrimSpace(req.ScreenshotBase64) != "" {
		imgRes, imgErr := s.options.IM.Send(ctx, imbridge.SendRequest{
			Channel:     strings.TrimSpace(spec.Channel),
			Target:      strings.TrimSpace(spec.Target),
			Kind:        imbridge.SendKindImage,
			DataBase64:  strings.TrimSpace(req.ScreenshotBase64),
			FileName:    fmt.Sprintf("web-sentinel-%s.png", rec.ID),
			QueueOnMiss: true,
		})
		if imgErr != nil {
			s.logger.Warn("web-sentinel im screenshot failed", "rule", rec.RuleName, "error", imgErr)
			detail += "（文字已发，截图发送失败：" + imgErr.Error() + "）"
		} else if imgRes != nil && imgRes.OK {
			detail += "（含截图）"
		} else if imgRes != nil && imgRes.Queued {
			detail += "（文字已发，截图已入待发队列）"
		} else {
			imgReason := "未知错误"
			if imgRes != nil {
				for _, d := range imgRes.Deliveries {
					if !d.OK && strings.TrimSpace(d.Error) != "" {
						imgReason = strings.TrimSpace(d.Error)
						break
					}
				}
			}
			s.logger.Warn("web-sentinel im screenshot delivery rejected", "rule", rec.RuleName, "reason", imgReason)
			detail += "（文字已发，截图发送失败：" + imgReason + "）"
		}
	}

	return ActionOutcome{
		Kind:         "im",
		Status:       "ok",
		Detail:       detail,
		AttachmentID: rec.AttachmentID,
	}
}

// BuildExtensionZip packs extensions/web-sentinel/dist into an in-memory ZIP archive for one-click download.
func (s *Service) BuildExtensionZip() ([]byte, error) {
	distDir := s.resolveExtensionDistDir()
	if distDir == "" {
		return nil, errors.New("未找到已构建的浏览器插件目录（extensions/web-sentinel/dist）")
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	err := filepath.WalkDir(distDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(distDir, p)
		if err != nil {
			return err
		}
		zipPath := filepath.ToSlash(filepath.Join("astrorder-web-sentinel", rel))
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		fw, err := zw.Create(zipPath)
		if err != nil {
			return err
		}
		_, err = fw.Write(data)
		return err
	})
	if err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *Service) resolveExtensionDistDir() string {
	candidates := []string{}
	if trimmed := strings.TrimSpace(s.options.ExtensionDistDir); trimmed != "" {
		candidates = append(candidates, trimmed)
	}
	if wd, err := os.Getwd(); err == nil && wd != "" {
		candidates = append(candidates,
			filepath.Join(wd, "extensions", "web-sentinel", "dist"),
			filepath.Join(wd, "..", "extensions", "web-sentinel", "dist"),
		)
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "extensions", "web-sentinel", "dist"),
			filepath.Join(exeDir, "..", "extensions", "web-sentinel", "dist"),
			filepath.Join(exeDir, "web-sentinel-ext"),
		)
	}
	for _, dir := range candidates {
		manifest := filepath.Join(dir, "manifest.json")
		if info, err := os.Stat(manifest); err == nil && !info.IsDir() {
			if abs, err := filepath.Abs(dir); err == nil {
				return abs
			}
			return dir
		}
	}
	return ""
}

func decodeBase64Image(raw string) ([]byte, string, error) {
	trimmed := strings.TrimSpace(raw)
	mediaType := "image/png"
	if strings.HasPrefix(trimmed, "data:") {
		if idx := strings.Index(trimmed, ","); idx > 0 {
			header := trimmed[5:idx]
			if semi := strings.Index(header, ";"); semi > 0 {
				if mt := strings.TrimSpace(header[:semi]); mt != "" {
					mediaType = mt
				}
			}
			trimmed = trimmed[idx+1:]
		}
	}
	decoded, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		decoded, err = base64.RawStdEncoding.DecodeString(trimmed)
		if err != nil {
			return nil, "", err
		}
	}
	if len(decoded) > maxScreenshotBytes {
		return nil, "", fmt.Errorf("screenshot exceeds %d bytes", maxScreenshotBytes)
	}
	return decoded, mediaType, nil
}

func stringField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func boolField(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	v, _ := m[key].(bool)
	return v
}

func nonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func truncateRunes(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen-1]) + "…"
}
