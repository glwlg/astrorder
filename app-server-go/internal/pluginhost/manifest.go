package pluginhost

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	pluginIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,63}$`)
	mcpSlugPattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,47}$`)
	knownMCPAgents  = map[string]struct{}{
		"antigravity": {},
		"codex":       {},
		"hermes":      {},
		"grok":        {},
	}
	knownPerms = map[string]struct{}{
		PermNetworkOutbound:     {},
		PermWorkspaceGitRead:    {},
		PermWorkspaceFilesRead:  {},
		PermWorkspaceFilesWrite: {},
		PermStorageKV:           {},
		PermStorageSecrets:      {},
		PermAgentCapabilities:   {},
		PermUISlots:             {},
		PermSignalsProvide:      {},
		PermDesktopControl:      {},
	}
)

// PluginSignature carries an optional detached cryptographic signature over the
// normalized manifest and plugin directory contents.
type PluginSignature struct {
	Algorithm string `json:"algorithm,omitempty"`
	KeyID     string `json:"key_id,omitempty"`
	Value     string `json:"value,omitempty"`
}

// Manifest describes a builtin, official, or external Astrorder plugin (plugin.json).
type Manifest struct {
	SchemaVersion  int              `json:"schema_version"`
	ID             string           `json:"id"`
	Name           string           `json:"name"`
	Version        string           `json:"version"`
	Category       string           `json:"category,omitempty"`
	Description    string           `json:"description,omitempty"`
	Author         string           `json:"author,omitempty"`
	Homepage       string           `json:"homepage,omitempty"`
	Icon           string           `json:"icon,omitempty"`
	DefaultEnabled *bool            `json:"default_enabled,omitempty"`
	DependsOn      []string         `json:"depends_on,omitempty"`
	Permissions    []string         `json:"permissions,omitempty"`
	Signature      *PluginSignature `json:"signature,omitempty"`
	Frontend       *FrontendSpec    `json:"frontend,omitempty"`
	Backend        BackendSpec      `json:"backend"`
	Settings       SettingsSpec     `json:"settings"`
	Contributes    ContributesSpec  `json:"contributes"`
}

// FrontendSpec describes how a plugin's frontend module is loaded by the host.
type FrontendSpec struct {
	Mode       string   `json:"mode,omitempty"`        // "esm" | "iframe" | "builtin"
	Entry      string   `json:"entry,omitempty"`       // e.g. "ui/entry.js"
	Styles     []string `json:"styles,omitempty"`      // e.g. ["ui/entry.css"]
	SDKVersion string   `json:"sdk_version,omitempty"` // e.g. "^1.0"
}

// BackendSpec describes how a plugin handles dynamic HTTP / agent / signal calls.
type BackendSpec struct {
	Type    string            `json:"type"`
	Command []string          `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Health  string            `json:"health,omitempty"`
	URL     string            `json:"url,omitempty"`
}

// SettingsSpec describes how a plugin's settings are rendered and persisted.
type SettingsSpec struct {
	Mode         string         `json:"mode"`
	Schema       []SettingField `json:"schema,omitempty"`
	UIEntry      string         `json:"ui_entry,omitempty"`
	TestEndpoint string         `json:"test_endpoint,omitempty"`
}

// SettingOption represents one option for a "select" setting field.
type SettingOption struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// SettingField defines one declarative setting item for mode="schema".
type SettingField struct {
	Key          string          `json:"key"`
	Label        string          `json:"label"`
	Description  string          `json:"description,omitempty"`
	Type         string          `json:"type"`
	Required     bool            `json:"required,omitempty"`
	Placeholder  string          `json:"placeholder,omitempty"`
	DefaultValue any             `json:"default_value,omitempty"`
	Options      []SettingOption `json:"options,omitempty"`
	Min          *float64        `json:"min,omitempty"`
	Max          *float64        `json:"max,omitempty"`
	Step         *float64        `json:"step,omitempty"`
}

// ContributesSpec declares UI slots, pages, viewers, sidecar panels, appearance packs, agent capabilities, skills, MCP servers, and signal providers.
type ContributesSpec struct {
	UISlots           []UISlotContribution          `json:"ui_slots,omitempty"`
	Pages             []PageContribution            `json:"pages,omitempty"`
	Viewers           []ViewerContribution          `json:"viewers,omitempty"`
	SidecarPanels     []SidecarPanelContribution    `json:"sidecar_panels,omitempty"`
	IconPacks         []IconPackContribution        `json:"icon_packs,omitempty"`
	Skins             []SkinContribution            `json:"skins,omitempty"`
	SecretProviders   []SecretProviderContribution  `json:"secret_providers,omitempty"`
	MCPServers        []MCPServerContribution       `json:"mcp_servers,omitempty"`
	AgentCapabilities []AgentCapabilityContribution `json:"agent_capabilities,omitempty"`
	AgentSkills       []string                      `json:"agent_skills,omitempty"`
	Bots              []BotContribution             `json:"bots,omitempty"`
	SignalProviders   []SignalProviderContribution  `json:"signal_providers,omitempty"`
}

// MCPServerContribution declares an HTTP / Streamable-HTTP MCP server contributed by a plugin.
// URL, Headers, and StaticHeaders values may reference ${setting_key} placeholders resolved
// strictly server-side from the plugin's own KV settings and encrypted secrets.
type MCPServerContribution struct {
	Slug          string            `json:"slug"`
	DisplayName   string            `json:"display_name,omitempty"`
	Description   string            `json:"description,omitempty"`
	URL           string            `json:"url"`
	Headers       map[string]string `json:"headers,omitempty"`
	StaticHeaders map[string]string `json:"static_headers,omitempty"`
	RequireAuth   *bool             `json:"require_auth,omitempty"`
	AutoDispatch  *bool             `json:"auto_dispatch,omitempty"`
	Agents        []string          `json:"agents,omitempty"`
}

// BotSkillContribution declares a workspace SKILL.md seeded into a plugin Bot in plugin.json.
type BotSkillContribution struct {
	Slug    string `json:"slug"`
	File    string `json:"file,omitempty"`
	Content string `json:"content,omitempty"`
}

// BotContribution declares a plugin-managed specialist Bot inside plugin.json.
type BotContribution struct {
	ID            string                 `json:"id"`
	Slug          string                 `json:"slug"`
	Name          string                 `json:"name"`
	Description   string                 `json:"description,omitempty"`
	Icon          string                 `json:"icon,omitempty"`
	DefaultSubdir string                 `json:"default_subdir,omitempty"`
	Tags          []string               `json:"tags,omitempty"`
	Presets       []PluginBotPreset      `json:"presets,omitempty"`
	AgentsMDFile  string                 `json:"agents_md_file,omitempty"`
	AgentsMD      string                 `json:"agents_md,omitempty"`
	Skills        []BotSkillContribution `json:"skills,omitempty"`
	OfficeMode    bool                   `json:"office_mode,omitempty"`
}

// IconPackContribution declares an independently selectable UI icon pack contributed by a plugin.
type IconPackContribution struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Description  string   `json:"description,omitempty"`
	PreviewIcons []string `json:"preview_icons,omitempty"`
}

// SkinContribution declares an independently selectable UI skin/theme contributed by a plugin.
type SkinContribution struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Description  string            `json:"description,omitempty"`
	ColorSchemes []string          `json:"color_schemes,omitempty"`
	Preview      map[string]string `json:"preview,omitempty"`
}

// SecretProviderField describes one form field contributed by a secret-provider plugin.
type SecretProviderField struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Sensitive   bool   `json:"sensitive"`
	EnvName     string `json:"env_name,omitempty"`
	Required    bool   `json:"required,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
}

// SecretProviderTokenExchange describes a declarative short-lived token exchange rule contributed by a plugin.
type SecretProviderTokenExchange struct {
	URL           string            `json:"url"`
	Method        string            `json:"method,omitempty"`
	ContentType   string            `json:"content_type,omitempty"`
	Headers       map[string]string `json:"headers,omitempty"`
	BodyTemplate  string            `json:"body_template,omitempty"`
	TokenPath     string            `json:"token_path,omitempty"`
	ExpiresInPath string            `json:"expires_in_path,omitempty"`
	InjectIn      string            `json:"inject_in,omitempty"`
	InjectName    string            `json:"inject_name,omitempty"`
}

// SecretProviderErrorHint maps an upstream error pattern (regex or substring) to an actionable user hint.
type SecretProviderErrorHint struct {
	Match string `json:"match"`
	Hint  string `json:"hint"`
}

// SecretProviderContribution declares a platform-specific secret preset, diagnostic rules,
// and optional custom backend verification endpoint contributed by a plugin.
type SecretProviderContribution struct {
	ID                  string                       `json:"id"`
	Name                string                       `json:"name"`
	Description         string                       `json:"description,omitempty"`
	Icon                string                       `json:"icon,omitempty"`
	DefaultSlug         string                       `json:"default_slug,omitempty"`
	DefaultAllowedHosts []string                     `json:"default_allowed_hosts,omitempty"`
	Fields              []SecretProviderField        `json:"fields"`
	TokenExchange       *SecretProviderTokenExchange `json:"token_exchange,omitempty"`
	TestEndpoint        string                       `json:"test_endpoint,omitempty"`
	ErrorHints          []SecretProviderErrorHint    `json:"error_hints,omitempty"`
	UsageExamples       string                       `json:"usage_examples,omitempty"`
}

// PageContribution declares a workspace page contributed by a plugin.
type PageContribution struct {
	ID               string `json:"id"`
	Title            string `json:"title"`
	Path             string `json:"path,omitempty"`
	MobilePath       string `json:"mobile_path,omitempty"`
	Icon             string `json:"icon,omitempty"`
	Order            int    `json:"order,omitempty"`
	Category         string `json:"category,omitempty"`
	BadgeLabel       string `json:"badge_label,omitempty"`
	HideInOfficeMode bool   `json:"hide_in_office_mode,omitempty"`
}

// ViewerContribution declares a Sidecar artifact viewer contributed by a plugin.
type ViewerContribution struct {
	ID                   string   `json:"id"`
	Title                string   `json:"title"`
	Description          string   `json:"description,omitempty"`
	Extensions           []string `json:"extensions,omitempty"`
	MimeTypes            []string `json:"mime_types,omitempty"`
	BadgeLabel           string   `json:"badge_label,omitempty"`
	TabColor             string   `json:"tab_color,omitempty"`
	Category             string   `json:"category,omitempty"`
	Icon                 string   `json:"icon,omitempty"`
	Priority             int      `json:"priority,omitempty"`
	HideInOfficeMode     bool     `json:"hide_in_office_mode,omitempty"`
	UIEntry              string   `json:"ui_entry,omitempty"`
	ReadOnly             bool     `json:"read_only,omitempty"`
	DefaultForExtensions bool     `json:"default_for_extensions,omitempty"`
}

// UISlotContribution registers a declarative item into an Astrorder UI slot.
type UISlotContribution struct {
	Slot              string           `json:"slot"`
	ID                string           `json:"id"`
	Renderer          string           `json:"renderer"`
	Label             string           `json:"label,omitempty"`
	Badge             string           `json:"badge,omitempty"`
	Icon              string           `json:"icon,omitempty"`
	PollEndpoint      string           `json:"poll_endpoint,omitempty"`
	PollIntervalMS    int              `json:"poll_interval_ms,omitempty"`
	RequiresWorkspace bool             `json:"requires_workspace,omitempty"`
	OnClick           *SlotClickAction `json:"on_click,omitempty"`
}

// SlotClickAction specifies what happens when a user clicks a declarative UI slot item.
type SlotClickAction struct {
	OpenPanel string `json:"open_panel,omitempty"`
	URL       string `json:"url,omitempty"`
	Endpoint  string `json:"endpoint,omitempty"`
}

// SidecarPanelContribution registers a sidecar viewer panel contributed by the plugin.
type SidecarPanelContribution struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	BadgeLabel string `json:"badge_label,omitempty"`
	TabColor   string `json:"tab_color,omitempty"`
	MediaType  string `json:"media_type,omitempty"`
	UIEntry    string `json:"ui_entry,omitempty"`
	Icon       string `json:"icon,omitempty"`
}

// AgentCapabilityContribution exposes a capability to Astrorder agents & agent CLI.
type AgentCapabilityContribution struct {
	ID             string         `json:"id"`
	CLIAlias       []string       `json:"cli_alias,omitempty"`
	Summary        string         `json:"summary"`
	Endpoint       string         `json:"endpoint,omitempty"`
	InputSchema    map[string]any `json:"input_schema,omitempty"`
	RequiresCaller bool           `json:"requires_caller,omitempty"`
}

// SignalProviderContribution registers a signal feed provider (e.g. workspace.failure_signals).
type SignalProviderContribution struct {
	Kind     string `json:"kind"`
	Endpoint string `json:"endpoint,omitempty"`
}

// IsKnownPermission reports whether perm is one of the canonical extension permissions.
func IsKnownPermission(perm string) bool {
	_, ok := knownPerms[strings.TrimSpace(perm)]
	return ok
}

// ValidatePluginID checks that an extension ID satisfies the strict identifier contract.
func ValidatePluginID(id string) error {
	clean := strings.TrimSpace(id)
	if !pluginIDPattern.MatchString(clean) {
		return fmt.Errorf("%w: plugin id %q must match ^[a-z0-9][a-z0-9._-]{1,63}$", ErrInvalid, id)
	}
	if strings.Contains(clean, "..") || clean == "_sdk" {
		return fmt.Errorf("%w: plugin id %q is reserved or contains invalid sequence", ErrInvalid, id)
	}
	return nil
}

// LoadManifestFile reads, parses, normalizes, and validates a plugin.json file.
func LoadManifestFile(manifestPath string) (Manifest, error) {
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return Manifest{}, fmt.Errorf("%w: failed to read plugin.json: %v", ErrInvalid, err)
	}
	return ParseManifest(raw)
}

// ParseManifest unmarshals, normalizes, and validates plugin.json bytes.
func ParseManifest(raw []byte) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, fmt.Errorf("%w: invalid plugin.json: %v", ErrInvalid, err)
	}
	m.Normalize()
	if err := m.Validate(); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// Normalize fills sensible defaults and trims whitespace on manifest fields.
func (m *Manifest) Normalize() {
	m.ID = strings.TrimSpace(m.ID)
	m.Name = strings.TrimSpace(m.Name)
	m.Version = strings.TrimSpace(m.Version)
	m.Category = strings.TrimSpace(m.Category)
	if m.Category == "" {
		m.Category = "general"
	}
	m.Description = strings.TrimSpace(m.Description)
	m.Author = strings.TrimSpace(m.Author)
	m.Homepage = strings.TrimSpace(m.Homepage)
	m.Icon = strings.TrimSpace(m.Icon)

	if m.SchemaVersion == 0 {
		m.SchemaVersion = 1
	}

	m.Backend.Type = strings.ToLower(strings.TrimSpace(m.Backend.Type))
	if m.Backend.Type == "" {
		m.Backend.Type = BackendTypeNone
	}
	m.Backend.Health = strings.TrimSpace(m.Backend.Health)
	if m.Backend.Type == BackendTypeProcess && m.Backend.Health == "" {
		m.Backend.Health = "/health"
	}
	m.Backend.URL = strings.TrimRight(strings.TrimSpace(m.Backend.URL), "/")

	m.Settings.Mode = strings.ToLower(strings.TrimSpace(m.Settings.Mode))
	if m.Settings.Mode == "" {
		m.Settings.Mode = SettingsModeNone
	}
	m.Settings.UIEntry = strings.TrimSpace(m.Settings.UIEntry)
	m.Settings.TestEndpoint = strings.TrimSpace(m.Settings.TestEndpoint)

	for i := range m.Contributes.MCPServers {
		ms := &m.Contributes.MCPServers[i]
		ms.Slug = strings.ToLower(strings.TrimSpace(ms.Slug))
		ms.DisplayName = strings.TrimSpace(ms.DisplayName)
		ms.Description = strings.TrimSpace(ms.Description)
		ms.URL = strings.TrimSpace(ms.URL)
		if len(ms.Headers) > 0 {
			cleaned := make(map[string]string, len(ms.Headers))
			for k, v := range ms.Headers {
				ck := strings.TrimSpace(k)
				cv := strings.TrimSpace(v)
				if ck != "" && cv != "" {
					cleaned[ck] = cv
				}
			}
			ms.Headers = cleaned
		}
		if len(ms.StaticHeaders) > 0 {
			cleaned := make(map[string]string, len(ms.StaticHeaders))
			for k, v := range ms.StaticHeaders {
				ck := strings.TrimSpace(k)
				cv := strings.TrimSpace(v)
				if ck != "" && cv != "" {
					cleaned[ck] = cv
				}
			}
			ms.StaticHeaders = cleaned
		}
		if len(ms.Agents) > 0 {
			ms.Agents = normalizeLowerStrings(ms.Agents)
		}
	}
	if m.Settings.Mode == SettingsModeSchema &&
		m.Settings.TestEndpoint == "" &&
		m.Backend.Type == BackendTypeNone &&
		len(m.Contributes.MCPServers) > 0 {
		m.Settings.TestEndpoint = "_mcp/test"
	}

	if m.Frontend != nil {
		m.Frontend.Mode = strings.ToLower(strings.TrimSpace(m.Frontend.Mode))
		m.Frontend.Entry = strings.TrimSpace(m.Frontend.Entry)
		m.Frontend.SDKVersion = strings.TrimSpace(m.Frontend.SDKVersion)
		if m.Frontend.Mode == FrontendModeESM && m.Frontend.SDKVersion == "" {
			m.Frontend.SDKVersion = "^1.0"
		}
		if len(m.Frontend.Styles) > 0 {
			cleanedStyles := make([]string, 0, len(m.Frontend.Styles))
			for _, st := range m.Frontend.Styles {
				if trimmed := strings.TrimSpace(st); trimmed != "" {
					cleanedStyles = append(cleanedStyles, trimmed)
				}
			}
			m.Frontend.Styles = cleanedStyles
		}
	}

	for i := range m.Contributes.Pages {
		p := &m.Contributes.Pages[i]
		p.ID = strings.TrimSpace(p.ID)
		p.Title = strings.TrimSpace(p.Title)
		p.Path = strings.TrimSpace(p.Path)
		p.MobilePath = strings.TrimSpace(p.MobilePath)
		p.Icon = strings.TrimSpace(p.Icon)
		p.Category = strings.TrimSpace(p.Category)
		p.BadgeLabel = strings.TrimSpace(p.BadgeLabel)
	}
	for i := range m.Contributes.Viewers {
		v := &m.Contributes.Viewers[i]
		v.ID = strings.TrimSpace(v.ID)
		v.Title = strings.TrimSpace(v.Title)
		v.Description = strings.TrimSpace(v.Description)
		v.BadgeLabel = strings.TrimSpace(v.BadgeLabel)
		v.TabColor = strings.TrimSpace(v.TabColor)
		v.Category = strings.TrimSpace(v.Category)
		v.Icon = strings.TrimSpace(v.Icon)
		v.UIEntry = strings.TrimSpace(v.UIEntry)
		v.Extensions = normalizeFileExtensions(v.Extensions)
		v.MimeTypes = normalizeLowerStrings(v.MimeTypes)
	}

	if len(m.DependsOn) > 0 {
		seenDep := make(map[string]struct{}, len(m.DependsOn))
		dedupDeps := make([]string, 0, len(m.DependsOn))
		for _, dep := range m.DependsOn {
			trimmed := strings.TrimSpace(dep)
			if trimmed == "" {
				continue
			}
			if _, dup := seenDep[trimmed]; dup {
				continue
			}
			seenDep[trimmed] = struct{}{}
			dedupDeps = append(dedupDeps, trimmed)
		}
		m.DependsOn = dedupDeps
	}

	seenPerm := make(map[string]struct{}, len(m.Permissions))
	deduped := make([]string, 0, len(m.Permissions))
	for _, p := range m.Permissions {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		if _, dup := seenPerm[trimmed]; dup {
			continue
		}
		seenPerm[trimmed] = struct{}{}
		deduped = append(deduped, trimmed)
	}
	m.Permissions = deduped
}

// Validate checks manifest fields, permissions, backend spec, settings, and path safety.
func (m Manifest) Validate() error {
	if m.SchemaVersion != 1 {
		return fmt.Errorf("%w: unsupported schema_version %d (expected 1)", ErrInvalid, m.SchemaVersion)
	}
	if err := ValidatePluginID(m.ID); err != nil {
		return err
	}
	if strings.TrimSpace(m.Name) == "" {
		return fmt.Errorf("%w: plugin name is required", ErrInvalid)
	}
	if strings.TrimSpace(m.Version) == "" {
		return fmt.Errorf("%w: plugin version is required", ErrInvalid)
	}
	for _, perm := range m.Permissions {
		if !IsKnownPermission(perm) {
			return fmt.Errorf("%w: unknown permission %q", ErrInvalid, perm)
		}
	}
	for _, dep := range m.DependsOn {
		if err := ValidatePluginID(dep); err != nil {
			return fmt.Errorf("%w: invalid depends_on plugin id %q: %v", ErrInvalid, dep, err)
		}
		if dep == m.ID {
			return fmt.Errorf("%w: plugin %q cannot depend on itself", ErrInvalid, m.ID)
		}
	}

	// Backend validation.
	switch m.Backend.Type {
	case BackendTypeBuiltin, BackendTypeNone:
		// No extra requirements.
	case BackendTypeProcess:
		if len(m.Backend.Command) == 0 || strings.TrimSpace(m.Backend.Command[0]) == "" {
			return fmt.Errorf("%w: process backend requires non-empty command", ErrInvalid)
		}
		for _, tok := range m.Backend.Command {
			if err := validateNoPathTraversalToken(tok); err != nil {
				return fmt.Errorf("%w: invalid backend command token %q: %v", ErrInvalid, tok, err)
			}
		}
		for _, tok := range m.Backend.Args {
			if err := validateNoPathTraversalToken(tok); err != nil {
				return fmt.Errorf("%w: invalid backend arg %q: %v", ErrInvalid, tok, err)
			}
		}
		if m.Backend.Health != "" && !strings.HasPrefix(m.Backend.Health, "/") {
			return fmt.Errorf("%w: backend health endpoint must start with '/'", ErrInvalid)
		}
	case BackendTypeHTTP:
		if m.Backend.URL == "" {
			return fmt.Errorf("%w: http backend requires url", ErrInvalid)
		}
		parsed, err := url.Parse(m.Backend.URL)
		if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return fmt.Errorf("%w: invalid http backend url %q", ErrInvalid, m.Backend.URL)
		}
	default:
		return fmt.Errorf("%w: unsupported backend type %q", ErrInvalid, m.Backend.Type)
	}

	// Settings validation.
	switch m.Settings.Mode {
	case SettingsModeNone:
		// OK
	case SettingsModeSchema:
		seenKeys := map[string]struct{}{}
		for _, f := range m.Settings.Schema {
			key := strings.TrimSpace(f.Key)
			if key == "" {
				return fmt.Errorf("%w: setting field key is required", ErrInvalid)
			}
			if _, dup := seenKeys[key]; dup {
				return fmt.Errorf("%w: duplicate setting field key %q", ErrInvalid, key)
			}
			seenKeys[key] = struct{}{}
			switch strings.ToLower(strings.TrimSpace(f.Type)) {
			case "string", "secret", "boolean", "number", "select":
			default:
				return fmt.Errorf("%w: unsupported setting field type %q for key %q", ErrInvalid, f.Type, key)
			}
		}
	case SettingsModeCustomUI:
		if m.Backend.Type != BackendTypeBuiltin && !IsFrontendESM(m) {
			if m.Settings.UIEntry == "" {
				return fmt.Errorf("%w: custom_ui settings require ui_entry", ErrInvalid)
			}
			if _, err := ValidateRelativePluginPath(m.Settings.UIEntry); err != nil {
				return fmt.Errorf("%w: invalid settings.ui_entry: %v", ErrInvalid, err)
			}
		} else if m.Settings.UIEntry != "" {
			if _, err := ValidateRelativePluginPath(m.Settings.UIEntry); err != nil {
				return fmt.Errorf("%w: invalid settings.ui_entry: %v", ErrInvalid, err)
			}
		}
	default:
		return fmt.Errorf("%w: unsupported settings mode %q", ErrInvalid, m.Settings.Mode)
	}

	// Sidecar panel validation.
	seenPanels := map[string]struct{}{}
	for _, panel := range m.Contributes.SidecarPanels {
		pid := strings.TrimSpace(panel.ID)
		if pid == "" {
			return fmt.Errorf("%w: sidecar panel id is required", ErrInvalid)
		}
		if _, dup := seenPanels[pid]; dup {
			return fmt.Errorf("%w: duplicate sidecar panel id %q", ErrInvalid, pid)
		}
		seenPanels[pid] = struct{}{}
		if strings.TrimSpace(panel.UIEntry) != "" {
			if _, err := ValidateRelativePluginPath(panel.UIEntry); err != nil {
				return fmt.Errorf("%w: invalid sidecar panel %q ui_entry: %v", ErrInvalid, pid, err)
			}
		}
	}

	// UI slots validation.
	for _, slot := range m.Contributes.UISlots {
		if strings.TrimSpace(slot.Slot) == "" || strings.TrimSpace(slot.ID) == "" {
			return fmt.Errorf("%w: ui_slot requires non-empty slot and id", ErrInvalid)
		}
	}

	// Icon pack contributions validation.
	seenIconPacks := map[string]struct{}{}
	for _, pack := range m.Contributes.IconPacks {
		pid := strings.TrimSpace(pack.ID)
		if err := ValidatePluginID(pid); err != nil {
			return fmt.Errorf("%w: invalid icon_pack id %q: %v", ErrInvalid, pack.ID, err)
		}
		if strings.TrimSpace(pack.Name) == "" {
			return fmt.Errorf("%w: icon_pack %q requires non-empty name", ErrInvalid, pid)
		}
		if _, dup := seenIconPacks[pid]; dup {
			return fmt.Errorf("%w: duplicate icon_pack id %q", ErrInvalid, pid)
		}
		seenIconPacks[pid] = struct{}{}
	}

	// Skin contributions validation.
	seenSkins := map[string]struct{}{}
	for _, skin := range m.Contributes.Skins {
		sid := strings.TrimSpace(skin.ID)
		if err := ValidatePluginID(sid); err != nil {
			return fmt.Errorf("%w: invalid skin id %q: %v", ErrInvalid, skin.ID, err)
		}
		if strings.TrimSpace(skin.Name) == "" {
			return fmt.Errorf("%w: skin %q requires non-empty name", ErrInvalid, sid)
		}
		if _, dup := seenSkins[sid]; dup {
			return fmt.Errorf("%w: duplicate skin id %q", ErrInvalid, sid)
		}
		seenSkins[sid] = struct{}{}
	}

	// Secret provider contributions validation.
	seenSecretProviders := map[string]struct{}{}
	for _, sp := range m.Contributes.SecretProviders {
		spid := strings.TrimSpace(sp.ID)
		if err := ValidatePluginID(spid); err != nil {
			return fmt.Errorf("%w: invalid secret_provider id %q: %v", ErrInvalid, sp.ID, err)
		}
		if strings.TrimSpace(sp.Name) == "" {
			return fmt.Errorf("%w: secret_provider %q requires non-empty name", ErrInvalid, spid)
		}
		if _, dup := seenSecretProviders[spid]; dup {
			return fmt.Errorf("%w: duplicate secret_provider id %q", ErrInvalid, spid)
		}
		if len(sp.Fields) == 0 {
			return fmt.Errorf("%w: secret_provider %q requires at least one field", ErrInvalid, spid)
		}
		seenFieldKeys := map[string]struct{}{}
		for _, f := range sp.Fields {
			fk := strings.TrimSpace(f.Key)
			if fk == "" {
				return fmt.Errorf("%w: secret_provider %q field key is required", ErrInvalid, spid)
			}
			if _, dup := seenFieldKeys[fk]; dup {
				return fmt.Errorf("%w: secret_provider %q duplicate field key %q", ErrInvalid, spid, fk)
			}
			seenFieldKeys[fk] = struct{}{}
		}
		if ep := strings.TrimSpace(sp.TestEndpoint); ep != "" {
			if !strings.HasPrefix(ep, "/") || strings.Contains(ep, "..") {
				return fmt.Errorf("%w: secret_provider %q test_endpoint must start with '/' and not contain '..'", ErrInvalid, spid)
			}
		}
		seenSecretProviders[spid] = struct{}{}
	}

	// Agent skills path traversal validation.
	for _, skillPath := range m.Contributes.AgentSkills {
		if _, err := ValidateRelativePluginPath(skillPath); err != nil {
			return fmt.Errorf("%w: invalid agent_skills path %q: %v", ErrInvalid, skillPath, err)
		}
	}

	// Contributed MCP servers validation.
	seenMCP := map[string]struct{}{}
	for _, ms := range m.Contributes.MCPServers {
		slug := strings.ToLower(strings.TrimSpace(ms.Slug))
		if !mcpSlugPattern.MatchString(slug) {
			return fmt.Errorf("%w: invalid mcp_server slug %q (expected 1-48 lowercase [a-z0-9._-])", ErrInvalid, ms.Slug)
		}
		if _, dup := seenMCP[slug]; dup {
			return fmt.Errorf("%w: duplicate mcp_server slug %q", ErrInvalid, slug)
		}
		seenMCP[slug] = struct{}{}

		rawURL := strings.TrimSpace(ms.URL)
		if rawURL == "" {
			return fmt.Errorf("%w: mcp_server %q url is required", ErrInvalid, slug)
		}
		if strings.ContainsAny(rawURL, "\r\n\x00") {
			return fmt.Errorf("%w: mcp_server %q url contains invalid control characters", ErrInvalid, slug)
		}
		if !strings.Contains(rawURL, "${") {
			parsed, err := url.Parse(rawURL)
			if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || strings.TrimSpace(parsed.Host) == "" {
				return fmt.Errorf("%w: mcp_server %q url must be a valid http(s) URL or contain ${setting_key}", ErrInvalid, slug)
			}
		}
		for hk, hv := range ms.Headers {
			if strings.TrimSpace(hk) == "" || strings.ContainsAny(hk, ":\r\n\x00") || strings.ContainsAny(hv, "\r\n\x00") {
				return fmt.Errorf("%w: mcp_server %q contains invalid header %q", ErrInvalid, slug, hk)
			}
		}
		for hk, hv := range ms.StaticHeaders {
			if strings.TrimSpace(hk) == "" || strings.ContainsAny(hk, ":\r\n\x00") || strings.ContainsAny(hv, "\r\n\x00") {
				return fmt.Errorf("%w: mcp_server %q contains invalid static_header %q", ErrInvalid, slug, hk)
			}
		}
		for _, ag := range ms.Agents {
			if _, ok := knownMCPAgents[strings.ToLower(strings.TrimSpace(ag))]; !ok {
				return fmt.Errorf("%w: mcp_server %q specifies unsupported agent %q", ErrInvalid, slug, ag)
			}
		}
	}

	// Agent capabilities validation.
	seenCaps := map[string]struct{}{}
	for _, capItem := range m.Contributes.AgentCapabilities {
		cid := strings.TrimSpace(capItem.ID)
		if cid == "" || strings.ContainsAny(cid, "/\\ \t\r\n") {
			return fmt.Errorf("%w: invalid agent capability id %q", ErrInvalid, capItem.ID)
		}
		if _, dup := seenCaps[cid]; dup {
			return fmt.Errorf("%w: duplicate agent capability id %q", ErrInvalid, cid)
		}
		seenCaps[cid] = struct{}{}
	}

	// Signal providers validation.
	for _, sp := range m.Contributes.SignalProviders {
		if strings.TrimSpace(sp.Kind) == "" {
			return fmt.Errorf("%w: signal provider kind is required", ErrInvalid)
		}
	}

	// Frontend validation.
	if m.Frontend != nil {
		switch m.Frontend.Mode {
		case "":
			if m.Frontend.Entry != "" || len(m.Frontend.Styles) > 0 {
				return fmt.Errorf("%w: frontend.mode is required when entry or styles are specified", ErrInvalid)
			}
		case FrontendModeESM:
			if m.Frontend.Entry == "" {
				return fmt.Errorf("%w: frontend.mode %q requires non-empty entry", ErrInvalid, FrontendModeESM)
			}
			cleanEntry, err := ValidateRelativePluginPath(m.Frontend.Entry)
			if err != nil {
				return fmt.Errorf("%w: invalid frontend.entry: %v", ErrInvalid, err)
			}
			if hasHiddenPathSegment(cleanEntry) {
				return fmt.Errorf("%w: frontend.entry must not reference hidden files", ErrInvalid)
			}
			for _, style := range m.Frontend.Styles {
				cleanStyle, err := ValidateRelativePluginPath(style)
				if err != nil {
					return fmt.Errorf("%w: invalid frontend.styles entry %q: %v", ErrInvalid, style, err)
				}
				if hasHiddenPathSegment(cleanStyle) {
					return fmt.Errorf("%w: frontend.styles entry %q must not reference hidden files", ErrInvalid, style)
				}
			}
		case FrontendModeIframe, FrontendModeBuiltin:
			if m.Frontend.Entry != "" {
				cleanEntry, err := ValidateRelativePluginPath(m.Frontend.Entry)
				if err != nil {
					return fmt.Errorf("%w: invalid frontend.entry: %v", ErrInvalid, err)
				}
				if hasHiddenPathSegment(cleanEntry) {
					return fmt.Errorf("%w: frontend.entry must not reference hidden files", ErrInvalid)
				}
			}
			for _, style := range m.Frontend.Styles {
				cleanStyle, err := ValidateRelativePluginPath(style)
				if err != nil {
					return fmt.Errorf("%w: invalid frontend.styles entry %q: %v", ErrInvalid, style, err)
				}
				if hasHiddenPathSegment(cleanStyle) {
					return fmt.Errorf("%w: frontend.styles entry %q must not reference hidden files", ErrInvalid, style)
				}
			}
		default:
			return fmt.Errorf("%w: unsupported frontend mode %q", ErrInvalid, m.Frontend.Mode)
		}
	}

	// Contributed pages validation.
	seenPages := map[string]struct{}{}
	for _, page := range m.Contributes.Pages {
		pid := strings.TrimSpace(page.ID)
		if pid == "" || strings.ContainsAny(pid, "/\\ \t\r\n") {
			return fmt.Errorf("%w: invalid contributed page id %q", ErrInvalid, page.ID)
		}
		if _, dup := seenPages[pid]; dup {
			return fmt.Errorf("%w: duplicate contributed page id %q", ErrInvalid, pid)
		}
		seenPages[pid] = struct{}{}
		if strings.TrimSpace(page.Title) == "" {
			return fmt.Errorf("%w: contributed page %q title is required", ErrInvalid, pid)
		}
	}

	// Contributed viewers validation.
	seenViewers := map[string]struct{}{}
	for _, viewer := range m.Contributes.Viewers {
		vid := strings.TrimSpace(viewer.ID)
		if vid == "" || strings.ContainsAny(vid, "/\\ \t\r\n") {
			return fmt.Errorf("%w: invalid contributed viewer id %q", ErrInvalid, viewer.ID)
		}
		if _, dup := seenViewers[vid]; dup {
			return fmt.Errorf("%w: duplicate contributed viewer id %q", ErrInvalid, vid)
		}
		seenViewers[vid] = struct{}{}
		if strings.TrimSpace(viewer.Title) == "" {
			return fmt.Errorf("%w: contributed viewer %q title is required", ErrInvalid, vid)
		}
		if strings.TrimSpace(viewer.UIEntry) != "" {
			cleanEntry, err := ValidateRelativePluginPath(viewer.UIEntry)
			if err != nil {
				return fmt.Errorf("%w: invalid contributed viewer %q ui_entry: %v", ErrInvalid, vid, err)
			}
			if hasHiddenPathSegment(cleanEntry) {
				return fmt.Errorf("%w: contributed viewer %q ui_entry must not reference hidden files", ErrInvalid, vid)
			}
		}
	}

	return nil
}

// ValidateManifestForSource enforces source-scoped manifest rules on top of Manifest.Validate.
// In particular, backend.type="builtin" is only permitted for in-process builtins or bundled
// official plugins (OfficialPluginsDir) and is strictly rejected for external plugins.
func ValidateManifestForSource(source string, m Manifest) error {
	if err := m.Validate(); err != nil {
		return err
	}
	if source == SourceExternal && m.Backend.Type == BackendTypeBuiltin {
		return fmt.Errorf("%w: external plugin %q cannot declare backend type %q", ErrInvalid, m.ID, BackendTypeBuiltin)
	}
	return nil
}

// IsFrontendESM reports whether manifest declares an in-page ES module frontend.
func IsFrontendESM(m Manifest) bool {
	return m.Frontend != nil && m.Frontend.Mode == FrontendModeESM
}

// EffectiveDefaultEnabled returns the default enabled state for a plugin when the user
// has not explicitly persisted a toggle in plugins:enabled.
func EffectiveDefaultEnabled(source string, m Manifest) bool {
	switch source {
	case SourceBuiltin:
		if m.DefaultEnabled != nil {
			return *m.DefaultEnabled
		}
		return true
	case SourceOfficial:
		if m.DefaultEnabled != nil {
			return *m.DefaultEnabled
		}
		return false
	default:
		// Security boundary: untrusted external plugins never default to enabled.
		return false
	}
}

func hasHiddenPathSegment(cleanRel string) bool {
	for _, seg := range strings.Split(cleanRel, "/") {
		if strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return false
}

func normalizeFileExtensions(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		v := strings.ToLower(strings.TrimSpace(raw))
		if v == "" {
			continue
		}
		if !strings.HasPrefix(v, ".") {
			v = "." + v
		}
		if v == "." {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func normalizeLowerStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		v := strings.ToLower(strings.TrimSpace(s))
		if v == "" {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

// ValidateRelativePluginPath verifies that rel stays strictly inside the plugin directory
// with no path traversal, absolute prefixes, drive letters, backslashes, or null bytes.
func ValidateRelativePluginPath(rel string) (string, error) {
	trimmed := strings.TrimSpace(rel)
	if trimmed == "" {
		return "", fmt.Errorf("path is empty")
	}
	if strings.ContainsRune(trimmed, 0) {
		return "", fmt.Errorf("path contains null byte")
	}
	if strings.Contains(trimmed, "\\") {
		return "", fmt.Errorf("backslashes are not allowed in relative plugin path")
	}
	if strings.HasPrefix(trimmed, "/") || filepath.IsAbs(trimmed) {
		return "", fmt.Errorf("absolute path is not allowed")
	}
	if len(trimmed) >= 2 && trimmed[1] == ':' {
		return "", fmt.Errorf("drive-qualified path is not allowed")
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == ".." {
			return "", fmt.Errorf("path traversal '..' is not allowed")
		}
	}
	cleaned := path.Clean(trimmed)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("path escapes plugin directory")
	}
	return cleaned, nil
}

func validateNoPathTraversalToken(tok string) error {
	if strings.ContainsRune(tok, 0) {
		return fmt.Errorf("contains null byte")
	}
	normalized := strings.ReplaceAll(tok, "\\", "/")
	for _, seg := range strings.Split(normalized, "/") {
		if seg == ".." {
			return fmt.Errorf("path traversal '..' is not allowed")
		}
	}
	return nil
}
