package browser

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/store"
)

const redactionConfigPrefKey = "browser:redaction_config"

// RedactionBuiltinRules toggles built-in sensitive detectors.
type RedactionBuiltinRules struct {
	PasswordInputs   bool `json:"password_inputs"`
	SecretsAndTokens bool `json:"secrets_and_tokens"`
	VaultSecrets     bool `json:"vault_secrets"`
	Phone            bool `json:"phone"`
	IDCard           bool `json:"id_card"`
	BankCard         bool `json:"bank_card"`
	Email            bool `json:"email"`
	PrivateIP        bool `json:"private_ip"`
}

// RedactionCustomTerm represents a user-supplied sensitive term ("你的词") such as
// company names, internal project codenames, client names, employee names, or regexes.
type RedactionCustomTerm struct {
	ID            string `json:"id"`
	Pattern       string `json:"pattern"`
	Category      string `json:"category"` // company | project | person | domain | custom
	Label         string `json:"label,omitempty"`
	IsRegex       bool   `json:"is_regex"`
	CaseSensitive bool   `json:"case_sensitive"`
	Enabled       bool   `json:"enabled"`
	Note          string `json:"note,omitempty"`
}

// RedactionSiteRule defines per-host CSS selector masks, full-page masks, or host exclusions.
type RedactionSiteRule struct {
	ID           string   `json:"id"`
	HostPattern  string   `json:"host_pattern"`
	Selectors    []string `json:"selectors"`
	FullPageMask bool     `json:"full_page_mask"`
	Disabled     bool     `json:"disabled"`
	Enabled      bool     `json:"enabled"`
	Note         string   `json:"note,omitempty"`
}

// RedactionFileSandboxMount represents one user-configured local/WSL document directory
// projected through the Rust FUSE selective document redaction sandbox (astrorder-redactfs).
type RedactionFileSandboxMount struct {
	ID         string `json:"id"`
	SourcePath string `json:"source_path"`
	MountPath  string `json:"mount_path,omitempty"`
	Note       string `json:"note,omitempty"`
	Enabled    bool   `json:"enabled"`
}

// RedactionFileSandboxConfig controls the Rust FUSE document-redaction sandbox
// (txt/md/csv/log/Office OpenXML; source code and .git pass through untouched).
type RedactionFileSandboxConfig struct {
	Enabled          bool                        `json:"enabled"`
	Extensions       []string                    `json:"extensions"`
	MaxFileMB        int                         `json:"max_file_mb"`
	ReadonlyRedacted bool                        `json:"readonly_redacted"`
	RedactFilenames  bool                        `json:"redact_filenames"`
	Mounts           []RedactionFileSandboxMount `json:"mounts"`
}

// RedactionConfig controls automatic browser screenshot, DOM snapshot, and document sandbox redaction.
type RedactionConfig struct {
	ConfigVersion int                        `json:"config_version,omitempty"`
	Enabled       bool                       `json:"enabled"`
	Scope         string                     `json:"scope"`       // "model_only" (default) | "all"
	RenderMode    string                     `json:"render_mode"` // "inline" (default) | "label" | "mask"
	ShowBanner    bool                       `json:"show_banner"`
	BuiltinRules  RedactionBuiltinRules      `json:"builtin_rules"`
	CustomTerms   []RedactionCustomTerm      `json:"custom_terms"`
	SiteRules     []RedactionSiteRule        `json:"site_rules"`
	FileSandbox   RedactionFileSandboxConfig `json:"file_sandbox"`
	UpdatedAt     string                     `json:"updated_at,omitempty"`
}

const currentRedactionConfigVersion = 2

func defaultFileSandboxExtensions() []string {
	return []string{"txt", "md", "markdown", "csv", "tsv", "log", "docx", "xlsx", "pptx"}
}

// DefaultRedactionConfig returns safe out-of-the-box privacy redaction settings.
func DefaultRedactionConfig() RedactionConfig {
	return RedactionConfig{
		ConfigVersion: currentRedactionConfigVersion,
		Enabled:       true,
		Scope:         "model_only",
		RenderMode:    "inline",
		ShowBanner:    false,
		BuiltinRules: RedactionBuiltinRules{
			PasswordInputs:   true,
			SecretsAndTokens: true,
			VaultSecrets:     true,
			Phone:            true,
			IDCard:           true,
			BankCard:         true,
			Email:            true,
			PrivateIP:        false,
		},
		CustomTerms: []RedactionCustomTerm{},
		SiteRules:   []RedactionSiteRule{},
		FileSandbox: RedactionFileSandboxConfig{
			Enabled:          true,
			Extensions:       defaultFileSandboxExtensions(),
			MaxFileMB:        30,
			ReadonlyRedacted: true,
			RedactFilenames:  true,
			Mounts:           []RedactionFileSandboxMount{},
		},
	}
}

func randomShortID(prefix string) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

// NormalizeAndValidate sanitizes and validates a RedactionConfig before persistence.
func (c *RedactionConfig) NormalizeAndValidate() error {
	if c == nil {
		return fmt.Errorf("redaction config is nil")
	}
	scope := strings.ToLower(strings.TrimSpace(c.Scope))
	if scope != "all" {
		scope = "model_only"
	}
	c.Scope = scope

	mode := strings.ToLower(strings.TrimSpace(c.RenderMode))
	switch mode {
	case "inline", "label", "mask":
		c.RenderMode = mode
	default:
		c.RenderMode = "inline"
	}
	if c.ConfigVersion < currentRedactionConfigVersion {
		c.ConfigVersion = currentRedactionConfigVersion
	}

	validTermCats := map[string]bool{
		"company": true,
		"project": true,
		"person":  true,
		"domain":  true,
		"custom":  true,
	}
	cleanTerms := make([]RedactionCustomTerm, 0, len(c.CustomTerms))
	seenID := make(map[string]bool, len(c.CustomTerms))
	for _, t := range c.CustomTerms {
		pattern := strings.TrimSpace(t.Pattern)
		if pattern == "" {
			continue
		}
		if t.IsRegex {
			if _, err := regexp.Compile(pattern); err != nil {
				return fmt.Errorf("自定义正则 %q 语法无效: %w", pattern, err)
			}
		}
		cat := strings.ToLower(strings.TrimSpace(t.Category))
		if !validTermCats[cat] {
			cat = "company"
		}
		id := strings.TrimSpace(t.ID)
		if id == "" || seenID[id] {
			id = randomShortID("term")
		}
		seenID[id] = true
		cleanTerms = append(cleanTerms, RedactionCustomTerm{
			ID:            id,
			Pattern:       pattern,
			Category:      cat,
			Label:         strings.TrimSpace(t.Label),
			IsRegex:       t.IsRegex,
			CaseSensitive: t.CaseSensitive,
			Enabled:       t.Enabled,
			Note:          strings.TrimSpace(t.Note),
		})
	}
	c.CustomTerms = cleanTerms

	cleanSites := make([]RedactionSiteRule, 0, len(c.SiteRules))
	seenSite := make(map[string]bool, len(c.SiteRules))
	for _, sr := range c.SiteRules {
		host := strings.ToLower(strings.TrimSpace(sr.HostPattern))
		if host == "" {
			continue
		}
		host = strings.TrimPrefix(host, "https://")
		host = strings.TrimPrefix(host, "http://")
		if idx := strings.IndexByte(host, '/'); idx >= 0 {
			host = host[:idx]
		}
		if host == "" {
			continue
		}
		id := strings.TrimSpace(sr.ID)
		if id == "" || seenSite[id] {
			id = randomShortID("site")
		}
		seenSite[id] = true
		selectors := make([]string, 0, len(sr.Selectors))
		for _, sel := range sr.Selectors {
			if trimmed := strings.TrimSpace(sel); trimmed != "" {
				selectors = append(selectors, trimmed)
			}
		}
		cleanSites = append(cleanSites, RedactionSiteRule{
			ID:           id,
			HostPattern:  host,
			Selectors:    selectors,
			FullPageMask: sr.FullPageMask,
			Disabled:     sr.Disabled,
			Enabled:      sr.Enabled,
			Note:         strings.TrimSpace(sr.Note),
		})
	}
	c.SiteRules = cleanSites

	// Normalize FileSandbox settings
	cleanExts := make([]string, 0, len(c.FileSandbox.Extensions))
	seenExt := make(map[string]bool)
	for _, rawExt := range c.FileSandbox.Extensions {
		e := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(rawExt), "."))
		if e != "" && !seenExt[e] {
			seenExt[e] = true
			cleanExts = append(cleanExts, e)
		}
	}
	if len(cleanExts) == 0 {
		cleanExts = defaultFileSandboxExtensions()
	}
	c.FileSandbox.Extensions = cleanExts
	if c.FileSandbox.MaxFileMB <= 0 {
		c.FileSandbox.MaxFileMB = 30
	} else if c.FileSandbox.MaxFileMB > 200 {
		c.FileSandbox.MaxFileMB = 200
	}
	cleanMounts := make([]RedactionFileSandboxMount, 0, len(c.FileSandbox.Mounts))
	seenMount := make(map[string]bool)
	for _, m := range c.FileSandbox.Mounts {
		src := strings.TrimSpace(m.SourcePath)
		if src == "" {
			continue
		}
		id := strings.TrimSpace(m.ID)
		if id == "" || seenMount[id] {
			id = randomShortID("mnt")
		}
		seenMount[id] = true
		cleanMounts = append(cleanMounts, RedactionFileSandboxMount{
			ID:         id,
			SourcePath: src,
			MountPath:  strings.TrimSpace(m.MountPath),
			Note:       strings.TrimSpace(m.Note),
			Enabled:    m.Enabled,
		})
	}
	c.FileSandbox.Mounts = cleanMounts
	return nil
}

// MatchSiteHost checks if a page host matches a glob-like host pattern (e.g. "*.company.com" or "oa.corp.local").
func MatchSiteHost(pageHost, pattern string) bool {
	h := strings.ToLower(strings.TrimSpace(pageHost))
	p := strings.ToLower(strings.TrimSpace(pattern))
	if h == "" || p == "" {
		return false
	}
	if idx := strings.IndexByte(h, ':'); idx >= 0 {
		h = h[:idx]
	}
	if p == "*" {
		return true
	}
	if strings.HasPrefix(p, "*.") {
		suffix := p[1:] // ".company.com"
		base := p[2:]   // "company.com"
		return h == base || strings.HasSuffix(h, suffix)
	}
	return h == p
}

// ExtractDomain returns a normalized lowercase host name for URL reporting.
func ExtractDomain(rawURL string) string {
	u := strings.TrimSpace(rawURL)
	if u == "" || u == "about:blank" {
		return ""
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return ""
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if host == "" && parsed.Scheme != "" {
		return parsed.Scheme
	}
	return host
}

// LoadRedactionConfig loads RedactionConfig from SQLite workspace_preferences, falling back to defaults.
func LoadRedactionConfig(ctx context.Context, st *store.Store) RedactionConfig {
	cfg := DefaultRedactionConfig()
	if st == nil {
		return cfg
	}
	pref, err := st.GetPreference(ctx, redactionConfigPrefKey)
	if err != nil || !pref.Exists || pref.Value == nil {
		return cfg
	}
	b, err := json.Marshal(pref.Value)
	if err != nil {
		return cfg
	}
	// Reset ConfigVersion to 0 before unmarshaling so legacy v1 JSON lacking
	// "config_version" is detected and migrated cleanly to v2 defaults.
	cfg.ConfigVersion = 0
	if err := json.Unmarshal(b, &cfg); err != nil {
		return DefaultRedactionConfig()
	}
	// Seamless one-time migration from v1 (boxed label + top overlay banner) to v2
	// (in-place equal-length replacement + non-intrusive default off banner).
	if cfg.ConfigVersion < currentRedactionConfigVersion {
		if cfg.RenderMode == "" || cfg.RenderMode == "label" {
			cfg.RenderMode = "inline"
		}
		cfg.ShowBanner = false
		cfg.ConfigVersion = currentRedactionConfigVersion
	}
	_ = cfg.NormalizeAndValidate()
	return cfg
}

// SaveRedactionConfig validates and saves RedactionConfig to SQLite workspace_preferences.
func SaveRedactionConfig(ctx context.Context, st *store.Store, cfg RedactionConfig) (RedactionConfig, error) {
	if err := cfg.NormalizeAndValidate(); err != nil {
		return RedactionConfig{}, err
	}
	cfg.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if st == nil {
		return cfg, nil
	}
	var asAny any
	b, err := json.Marshal(cfg)
	if err != nil {
		return RedactionConfig{}, err
	}
	if err := json.Unmarshal(b, &asAny); err != nil {
		return RedactionConfig{}, err
	}
	if err := st.SetPreference(ctx, redactionConfigPrefKey, asAny, true); err != nil {
		return RedactionConfig{}, err
	}
	return cfg, nil
}
