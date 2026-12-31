package store

import (
	"context"
	"strings"
)

const (
	PrefPluginsEnabled         = "plugins:enabled"
	PrefPluginsConfig          = "plugins:config"
	PrefPluginsDefaultsVersion = "plugins:defaults_version"
	PluginsDefaultsVersionV1   = "curated-v1"
	PluginsDefaultsVersionV2   = "curated-v2"
)

// LegacyDefaultEnabledPluginIDs lists the official plugins whose default changed
// from enabled to disabled in curated-v1.
var LegacyDefaultEnabledPluginIDs = []string{
	"workspace-noosphere",
	"workspace-digest",
	"workspace-groups",
	"workspace-collab-stage",
	"workspace-monitor",
	"workspace-analytics-gateway",
	"workspace-backups",
	"workspace-learning-radar",
	"excalidraw-viewer",
	"bastion-ssh",
	"colab-compute",
	"dbx-viewer",
	"gitlab-ci-viewer",
}

// LegacyDefaultEnabledPluginIDsV2 lists voice and developer/advanced built-in
// viewer plugins whose default changed from enabled to disabled in curated-v2.
var LegacyDefaultEnabledPluginIDsV2 = []string{
	"voice-input",
	"voice-tts",
	"mermaid-viewer",
	"diff-viewer",
	"git-diff-viewer",
	"git-worktrees-viewer",
	"xterm-viewer",
	"blackboard-viewer",
	"memory-viewer",
	"agent-graph-viewer",
	"browser-mirror-viewer",
	"web-ai-viewer",
	"sidecar-chat-viewer",
}

// DefaultDisabledPluginIDs enumerates built-in and official plugins that default
// to OFF on fresh installs until explicitly enabled by the user in plugins:enabled.
// Keep aligned with plugins/official/*/plugin.json, astrorder-mygo/internal/state/m2_nav.go,
// and frontend/src/features/plugins/pluginSettingsStore.ts.
var DefaultDisabledPluginIDs = map[string]bool{
	"workspace-noosphere":         true,
	"workspace-noosphere-avatar":  true,
	"workspace-digest":            true,
	"workspace-groups":            true,
	"workspace-collab-stage":      true,
	"workspace-monitor":           true,
	"workspace-analytics-gateway": true,
	"workspace-backups":           true,
	"workspace-learning-radar":    true,
	"wechat-mp-secret":            true,
	"excalidraw-viewer":           true,
	"three-viewer":                true,
	"bastion-ssh":                 true,
	"colab-compute":               true,
	"dbx-viewer":                  true,
	"gitlab-ci-viewer":            true,
	"desktop-control":             true,
	"workflow-git-worktree":       true,
	"voice-input":                 true,
	"voice-tts":                   true,
	"mermaid-viewer":              true,
	"diff-viewer":                 true,
	"git-diff-viewer":             true,
	"git-worktrees-viewer":        true,
	"xterm-viewer":                true,
	"blackboard-viewer":           true,
	"memory-viewer":               true,
	"agent-graph-viewer":          true,
	"browser-mirror-viewer":       true,
	"web-ai-viewer":               true,
	"sidecar-chat-viewer":         true,
}

// DefaultPluginEnabled reports whether pluginID defaults to enabled when no
// explicit toggle has been persisted in plugins:enabled.
func DefaultPluginEnabled(pluginID string) bool {
	id := strings.TrimSpace(pluginID)
	if id == "" {
		return true
	}
	return !DefaultDisabledPluginIDs[id]
}

var AgentKinds = []string{"antigravity", "codex", "hermes", "grok"}

func CanonicalAgentKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "antigravity", "antigravity-ssh", "agy":
		return "antigravity"
	case "codex", "codex-ssh":
		return "codex"
	case "hermes", "ssh-hermes", "hermes-ssh":
		return "hermes"
	case "grok", "grok-ssh":
		return "grok"
	default:
		return strings.ToLower(strings.TrimSpace(kind))
	}
}

func AgentPluginID(kind string) string {
	c := CanonicalAgentKind(kind)
	switch c {
	case "antigravity", "codex", "hermes", "grok":
		return "agent-" + c
	default:
		return ""
	}
}

// ReadEnabledAgentKinds returns the enabled flag for each canonical Agent kind.
// Kinds without an explicit saved preference default to true until bootstrap runs.
func (s *Store) ReadEnabledAgentKinds(ctx context.Context) map[string]bool {
	result := map[string]bool{
		"antigravity": true,
		"codex":       true,
		"hermes":      true,
		"grok":        true,
	}
	if s == nil {
		return result
	}
	pref, err := s.GetPreference(ctx, PrefPluginsEnabled)
	if err != nil || !pref.Exists {
		return result
	}
	saved, ok := pref.Value.(map[string]any)
	if !ok {
		return result
	}
	for _, kind := range AgentKinds {
		if raw, exists := saved[AgentPluginID(kind)]; exists {
			if flag, ok := raw.(bool); ok {
				result[kind] = flag
			}
		}
	}
	return result
}

// ReadLocalExecutableOverride returns the saved custom local executable path
// for a plugin ID (e.g. "agent-codex" or "toolchain-uv"), or "" if unset.
func (s *Store) ReadLocalExecutableOverride(ctx context.Context, pluginID string) string {
	if s == nil || strings.TrimSpace(pluginID) == "" {
		return ""
	}
	pref, err := s.GetPreference(ctx, PrefPluginsConfig)
	if err != nil || !pref.Exists {
		return ""
	}
	saved, ok := pref.Value.(map[string]any)
	if !ok {
		return ""
	}
	cfg, ok := saved[pluginID].(map[string]any)
	if !ok {
		return ""
	}
	val, _ := cfg["executable"].(string)
	return strings.TrimSpace(val)
}

// SavePluginConfigValue persists one config key under plugins:config[pluginID].
func (s *Store) SavePluginConfigValue(ctx context.Context, pluginID, key string, value any) error {
	if s == nil {
		return nil
	}
	all := map[string]any{}
	if pref, err := s.GetPreference(ctx, PrefPluginsConfig); err != nil {
		return err
	} else if pref.Exists {
		if saved, ok := pref.Value.(map[string]any); ok {
			for k, v := range saved {
				all[k] = v
			}
		}
	}
	entry, ok := all[pluginID].(map[string]any)
	if !ok || entry == nil {
		entry = map[string]any{}
	}
	cloned := make(map[string]any, len(entry)+1)
	for k, v := range entry {
		cloned[k] = v
	}
	if strVal, ok := value.(string); ok && strings.TrimSpace(strVal) == "" {
		delete(cloned, key)
	} else {
		cloned[key] = value
	}
	all[pluginID] = cloned
	return s.SetPreference(ctx, PrefPluginsConfig, all, true)
}

// BootstrapAgentPluginDefaults initializes missing agent-* plugin flags once
// using existing agents/connection choices plus an optional local binary probe.
// Existing saved flags are never overwritten.
func (s *Store) BootstrapAgentPluginDefaults(ctx context.Context, probeInstalled func(kind string) bool) (map[string]bool, error) {
	if s == nil {
		return map[string]bool{}, nil
	}
	enabled := map[string]bool{}
	if pref, err := s.GetPreference(ctx, PrefPluginsEnabled); err != nil {
		return nil, err
	} else if pref.Exists {
		if saved, ok := pref.Value.(map[string]any); ok {
			for id, raw := range saved {
				if key := strings.TrimSpace(id); key != "" {
					if flag, ok := raw.(bool); ok {
						enabled[key] = flag
					}
				}
			}
		}
	}

	missing := make([]string, 0, len(AgentKinds))
	for _, kind := range AgentKinds {
		if _, exists := enabled[AgentPluginID(kind)]; !exists {
			missing = append(missing, kind)
		}
	}
	if len(missing) == 0 {
		return enabled, nil
	}

	knownActive := map[string]bool{}
	if agents, err := s.ListCurrentAgents(ctx); err == nil {
		for _, a := range agents {
			k, _ := a["kind"].(string)
			if ck := CanonicalAgentKind(k); ck != "" {
				knownActive[ck] = true
			}
		}
	}
	for _, kind := range missing {
		if chosen, present, err := s.GetAgentConnectionChoice(ctx, "local:"+kind); err == nil && present && chosen {
			knownActive[kind] = true
		}
	}

	for _, kind := range missing {
		active := knownActive[kind]
		if !active && probeInstalled != nil {
			active = probeInstalled(kind)
		}
		enabled[AgentPluginID(kind)] = active
	}

	if err := s.SetPreference(ctx, PrefPluginsEnabled, enabled, true); err != nil {
		return nil, err
	}
	return enabled, nil
}

// SetAgentPluginEnabled explicitly enables or disables the built-in agent plugin
// for kind (e.g. "codex" -> "agent-codex") while preserving all other saved flags.
func (s *Store) SetAgentPluginEnabled(ctx context.Context, kind string, flag bool) error {
	if s == nil {
		return nil
	}
	pluginID := AgentPluginID(kind)
	if pluginID == "" {
		return nil
	}
	enabled := map[string]any{}
	if pref, err := s.GetPreference(ctx, PrefPluginsEnabled); err != nil {
		return err
	} else if pref.Exists {
		if saved, ok := pref.Value.(map[string]any); ok {
			for k, v := range saved {
				enabled[k] = v
			}
		}
	}
	if cur, exists := enabled[pluginID]; exists {
		if curBool, ok := cur.(bool); ok && curBool == flag {
			return nil
		}
	}
	enabled[pluginID] = flag
	return s.SetPreference(ctx, PrefPluginsEnabled, enabled, true)
}

// MigrateCuratedPluginDefaults ensures fresh installs use curated defaults
// (DefaultDisabledPluginIDs OFF) while existing installations upgrading from
// pre-curated or curated-v1 releases preserve plugins that previously defaulted to ON.
//
// Safe and idempotent: guarded by PrefPluginsDefaultsVersion so once recorded,
// subsequent startups and user toggles are never overwritten.
func (s *Store) MigrateCuratedPluginDefaults(ctx context.Context) (bool, error) {
	if s == nil || s.db == nil {
		return false, nil
	}
	verPref, err := s.GetPreference(ctx, PrefPluginsDefaultsVersion)
	if err != nil {
		return false, err
	}
	curVer := ""
	if verPref.Exists {
		if str, ok := verPref.Value.(string); ok {
			curVer = strings.TrimSpace(str)
		}
	}
	if curVer == PluginsDefaultsVersionV2 {
		return false, nil
	}

	var backfillIDs []string
	if curVer == PluginsDefaultsVersionV1 {
		// Upgrading from curated-v1 -> curated-v2: preserve existing v1 decisions,
		// backfill only newly demoted v2 voice/dev viewer defaults.
		backfillIDs = LegacyDefaultEnabledPluginIDsV2
	} else {
		hasLegacy, err := s.hasExistingInstallHistory(ctx)
		if err != nil {
			return false, err
		}
		if !hasLegacy {
			if err := s.SetPreference(ctx, PrefPluginsDefaultsVersion, PluginsDefaultsVersionV2, true); err != nil {
				return false, err
			}
			return false, nil
		}
		backfillIDs = append(append([]string(nil), LegacyDefaultEnabledPluginIDs...), LegacyDefaultEnabledPluginIDsV2...)
	}

	enabled := map[string]any{}
	if pref, err := s.GetPreference(ctx, PrefPluginsEnabled); err != nil {
		return false, err
	} else if pref.Exists {
		if saved, ok := pref.Value.(map[string]any); ok {
			for k, v := range saved {
				enabled[k] = v
			}
		}
	}

	changed := false
	for _, id := range backfillIDs {
		if _, exists := enabled[id]; !exists {
			enabled[id] = true
			changed = true
		}
	}
	if changed {
		if err := s.SetPreference(ctx, PrefPluginsEnabled, enabled, true); err != nil {
			return false, err
		}
	}
	if err := s.SetPreference(ctx, PrefPluginsDefaultsVersion, PluginsDefaultsVersionV2, true); err != nil {
		return false, err
	}
	return changed, nil
}

func (s *Store) hasExistingInstallHistory(ctx context.Context) (bool, error) {
	checks := []struct {
		query string
		args  []any
	}{
		{query: `SELECT 1 AS hit FROM sessions LIMIT 1`},
		{query: `SELECT 1 AS hit FROM projects LIMIT 1`},
		{query: `SELECT 1 AS hit FROM agents LIMIT 1`},
		{query: `SELECT 1 AS hit FROM workspace_preferences WHERE "key" != ? LIMIT 1`, args: []any{PrefPluginsDefaultsVersion}},
	}
	for _, chk := range checks {
		row, err := s.QueryRow(ctx, chk.query, chk.args...)
		if err != nil {
			return false, err
		}
		if row != nil {
			return true, nil
		}
	}
	return false, nil
}
