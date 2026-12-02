package bots

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// PluginBotSkill defines one workspace-local SKILL.md seeded into <workspace>/.agents/skills/<slug>/SKILL.md.
type PluginBotSkill struct {
	Slug    string
	Content string
}

// PluginBotSpec describes one specialist Bot injected by an enabled plugin.
type PluginBotSpec struct {
	PluginID      string
	ID            string
	Slug          string
	Name          string
	Description   string
	Icon          string
	DefaultSubdir string
	Tags          []string
	Presets       []BotPreset
	AgentsMD      string
	Skills        []PluginBotSkill
	OfficeMode    bool
}

// DefaultPluginBotWorkspace returns the default per-plugin Bot workspace inside the user's OS temp dir.
func DefaultPluginBotWorkspace(subdir string) string {
	clean := NormalizeSlug(subdir)
	if clean == "" {
		clean = "plugin-bot"
	}
	return filepath.Join(os.TempDir(), "astrorder-plugin-bots", clean)
}

func ensurePluginBotWorkspaceDir(workspace, agentsMD string, skills []PluginBotSkill) {
	ws := strings.TrimSpace(workspace)
	if ws == "" {
		return
	}
	if err := os.MkdirAll(ws, 0o755); err != nil {
		return
	}
	if strings.TrimSpace(agentsMD) != "" {
		agentsPath := filepath.Join(ws, "AGENTS.md")
		if _, err := os.Stat(agentsPath); os.IsNotExist(err) {
			_ = os.WriteFile(agentsPath, []byte(agentsMD), 0o644)
		}
	}
	for _, sk := range skills {
		slug := NormalizeSlug(sk.Slug)
		content := strings.TrimSpace(sk.Content)
		if slug == "" || content == "" {
			continue
		}
		skillDir := filepath.Join(ws, ".agents", "skills", slug)
		if err := os.MkdirAll(skillDir, 0o755); err != nil {
			continue
		}
		skillPath := filepath.Join(skillDir, "SKILL.md")
		if _, err := os.Stat(skillPath); os.IsNotExist(err) {
			if !strings.HasSuffix(content, "\n") {
				content += "\n"
			}
			_ = os.WriteFile(skillPath, []byte(content), 0o644)
		}
	}
}

// SyncPluginBots reconciles plugin-injected Bots with the set of currently enabled plugins.
// - Enabled plugins' Bots are created (with user temp dir workspace + AGENTS.md) or re-enabled
//   while strictly preserving any user-customized Workspace, DefaultAgentID, Model, or Name.
// - Disabled plugins' Bots are marked PluginDisabled=true (hidden from active lists & dispatch)
//   without losing the user's custom workspace path when re-enabled later.
// - User-created Bots (SourcePluginID == "") are never modified.
func (r *Registry) SyncPluginBots(ctx context.Context, enabledSpecs []PluginBotSpec, defaultAgentID string) error {
	if r == nil || r.store == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	items, err := r.loadLocked(ctx)
	if err != nil {
		return err
	}

	enabledByID := make(map[string]PluginBotSpec, len(enabledSpecs))
	for _, spec := range enabledSpecs {
		id := strings.TrimSpace(spec.ID)
		if id == "" || strings.TrimSpace(spec.PluginID) == "" || strings.TrimSpace(spec.Name) == "" {
			continue
		}
		enabledByID[id] = spec
	}

	changed := false
	seenIDs := map[string]bool{}
	now := time.Now().UTC().Format(time.RFC3339Nano)

	for i := range items {
		if strings.TrimSpace(items[i].SourcePluginID) == "" {
			continue
		}
		seenIDs[items[i].ID] = true
		spec, stillEnabled := enabledByID[items[i].ID]
		if !stillEnabled {
			if !items[i].PluginDisabled {
				items[i].PluginDisabled = true
				items[i].UpdatedAt = now
				changed = true
			}
			continue
		}
		if items[i].PluginDisabled {
			items[i].PluginDisabled = false
			items[i].UpdatedAt = now
			changed = true
		}
		if strings.TrimSpace(items[i].Workspace) == "" {
			items[i].Workspace = DefaultPluginBotWorkspace(nonEmpty(spec.DefaultSubdir, nonEmpty(spec.Slug, spec.PluginID)))
			items[i].UpdatedAt = now
			changed = true
		}
		if strings.TrimSpace(items[i].DefaultAgentID) == "" && strings.TrimSpace(defaultAgentID) != "" {
			items[i].DefaultAgentID = strings.TrimSpace(defaultAgentID)
			items[i].UpdatedAt = now
			changed = true
		}
		ensurePluginBotWorkspaceDir(items[i].Workspace, spec.AgentsMD, spec.Skills)
	}

	// Append newly enabled plugin bots not yet persisted
	for _, spec := range enabledSpecs {
		id := strings.TrimSpace(spec.ID)
		if id == "" || seenIDs[id] || strings.TrimSpace(spec.PluginID) == "" || strings.TrimSpace(spec.Name) == "" {
			continue
		}
		ws := DefaultPluginBotWorkspace(nonEmpty(spec.DefaultSubdir, nonEmpty(spec.Slug, spec.PluginID)))
		ensurePluginBotWorkspaceDir(ws, spec.AgentsMD, spec.Skills)

		slug := NormalizeSlug(nonEmpty(spec.Slug, spec.PluginID))
		if slug == "" {
			slug = "plugin-bot"
		}
		slug = ensureUniqueSlug(slug, "", items)

		notifyDefault := true
		items = append(items, BotProfile{
			ID:                  id,
			Slug:                slug,
			Name:                strings.TrimSpace(spec.Name),
			Description:         strings.TrimSpace(spec.Description),
			Icon:                strings.TrimSpace(spec.Icon),
			Workspace:           ws,
			DefaultAgentID:      strings.TrimSpace(defaultAgentID),
			DefaultApprovalMode: ApprovalModeAuto,
			DefaultNotifyCaller: &notifyDefault,
			Presets:             append([]BotPreset(nil), spec.Presets...),
			OfficeMode:          spec.OfficeMode,
			Tags:                append([]string(nil), spec.Tags...),
			SourcePluginID:      strings.TrimSpace(spec.PluginID),
			PluginDisabled:      false,
			CreatedAt:           now,
			UpdatedAt:           now,
		})
		seenIDs[id] = true
		changed = true
	}

	if !changed {
		return nil
	}
	return r.saveLocked(ctx, items)
}

// SyncPluginBots resolves the best default Agent ID from store and synchronizes plugin-injected Bots.
func (s *Service) SyncPluginBots(ctx context.Context, enabledSpecs []PluginBotSpec) error {
	if s == nil || s.registry == nil {
		return nil
	}
	defaultAgentID := s.pickDefaultAgentID(ctx)
	return s.registry.SyncPluginBots(ctx, enabledSpecs, defaultAgentID)
}

func (s *Service) pickDefaultAgentID(ctx context.Context) string {
	if s == nil || s.options.Store == nil {
		return ""
	}
	agents, err := s.options.Store.ListAgents(ctx)
	if err != nil || len(agents) == 0 {
		return ""
	}
	// Prefer a local interactive coding/assistant agent if available
	for _, a := range agents {
		if id, _ := a["id"].(string); strings.TrimSpace(id) != "" {
			kind, _ := a["kind"].(string)
			if kind == "antigravity" || kind == "codex" || kind == "claude" {
				return strings.TrimSpace(id)
			}
		}
	}
	if id, _ := agents[0]["id"].(string); strings.TrimSpace(id) != "" {
		return strings.TrimSpace(id)
	}
	return ""
}

// GetPluginBot returns the active BotProfile injected by pluginID, if enabled and present.
func (s *Service) GetPluginBot(ctx context.Context, pluginID string) (*BotProfile, error) {
	if s == nil || s.registry == nil {
		return nil, ErrNotFound
	}
	list, err := s.registry.List(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].SourcePluginID == strings.TrimSpace(pluginID) {
			found := list[i]
			return &found, nil
		}
	}
	return nil, ErrNotFound
}

// UpdatePluginBotWorkspace updates the workspace path of a plugin-injected Bot, creates the
// directory if needed, and seeds AGENTS.md and any plugin-contributed skills if absent in the new location.
func (s *Service) UpdatePluginBotWorkspace(ctx context.Context, pluginID, newWorkspace, fallbackAgentsMD string, fallbackSkills ...PluginBotSkill) (*BotProfile, error) {
	ws := strings.TrimSpace(newWorkspace)
	if ws == "" {
		return nil, fmt.Errorf("%w: 工作区路径不能为空", ErrInvalid)
	}
	bot, err := s.GetPluginBot(ctx, pluginID)
	if err != nil {
		return nil, err
	}
	ensurePluginBotWorkspaceDir(ws, fallbackAgentsMD, fallbackSkills)
	updated, err := s.registry.Update(ctx, bot.ID, UpdateBotRequest{
		Workspace: &ws,
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}
