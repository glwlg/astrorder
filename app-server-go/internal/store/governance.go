package store

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
)

const (
	PrefProjectGovernance        = "projects:governance"
	SensitivityNormal            = "normal"
	SensitivityHigh              = "high"
	DefaultSharedProfileMaxChars = 6000
	MinSharedProfileMaxChars     = 500
	MaxSharedProfileMaxChars     = 24000
)

// DefaultSensitivityRules are the built-in glob/substring patterns that trigger
// high-sensitivity masking-gateway guardrails when no custom rule list is stored.
var DefaultSensitivityRules = []string{
	"*09_账号与凭证*",
	"*保密协议*",
	"*密码*",
	"*漏洞*",
}

var governanceMu sync.Mutex

// ProjectGovernanceConfig stores project/tag shared work preference packs (P1-4),
// high-sensitivity masking-gateway guardrail rules (P1-5), and channel trust tags
// (which agents traverse a masking gateway and which models are company self-hosted).
// Note: office_mode ("办公") is NEVER treated as a company/sensitivity domain here.
type ProjectGovernanceConfig struct {
	SensitivityRules      []string            `json:"sensitivity_rules"`
	ProjectSensitivity    map[string]string   `json:"project_sensitivity"`
	ProjectSharedProfiles map[string][]string `json:"project_shared_profiles"`
	TagSharedProfiles     map[string][]string `json:"tag_shared_profiles"`
	SharedProfileMaxChars int                 `json:"shared_profile_max_chars"`
	AgentMasked           map[string]bool     `json:"agent_masked,omitempty"`
	SelfHostedModels      []string            `json:"self_hosted_models,omitempty"`
}

// SensitivityEval reports whether a delegation or file event hit high-sensitivity rules.
type SensitivityEval struct {
	Level        string   `json:"sensitivity"`
	Hit          bool     `json:"hit_sensitivity"`
	MatchedRules []string `json:"matched_rules,omitempty"`
}

// DefaultProjectGovernanceConfig returns the clean default governance config.
func DefaultProjectGovernanceConfig() ProjectGovernanceConfig {
	return ProjectGovernanceConfig{
		SensitivityRules:      append([]string(nil), DefaultSensitivityRules...),
		ProjectSensitivity:    map[string]string{},
		ProjectSharedProfiles: map[string][]string{},
		TagSharedProfiles:     map[string][]string{},
		SharedProfileMaxChars: DefaultSharedProfileMaxChars,
		AgentMasked:           map[string]bool{},
		SelfHostedModels:      []string{},
	}
}

// IsAgentMasked reports whether an agent traverses a masking gateway.
// Explicit entries in AgentMasked always win; otherwise codex / codex-ssh default to masked.
func (c ProjectGovernanceConfig) IsAgentMasked(agentID, agentKind string) bool {
	aid := strings.TrimSpace(agentID)
	if aid != "" && len(c.AgentMasked) > 0 {
		if v, ok := c.AgentMasked[aid]; ok {
			return v
		}
		for k, v := range c.AgentMasked {
			if strings.EqualFold(strings.TrimSpace(k), aid) {
				return v
			}
		}
	}
	switch strings.ToLower(strings.TrimSpace(agentKind)) {
	case "codex", "codex-ssh":
		return true
	default:
		return false
	}
}

// IsModelSelfHosted reports whether a model ID matches any entry in SelfHostedModels
// (exact case-insensitive match when no wildcard is present, or glob match with * / ?).
func (c ProjectGovernanceConfig) IsModelSelfHosted(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	if m == "" || len(c.SelfHostedModels) == 0 {
		return false
	}
	for _, patRaw := range c.SelfHostedModels {
		pat := strings.ToLower(strings.TrimSpace(patRaw))
		if pat == "" {
			continue
		}
		if strings.ContainsAny(pat, "*?") {
			if wildcardMatchRune([]rune(pat), []rune(m)) {
				return true
			}
		} else if pat == m {
			return true
		}
	}
	return false
}

// ChannelTrust classifies an (agent, model) channel as "self_hosted", "masked_gateway", or "external".
func (c ProjectGovernanceConfig) ChannelTrust(agentID, agentKind, model string) string {
	if c.IsModelSelfHosted(model) {
		return "self_hosted"
	}
	if c.IsAgentMasked(agentID, agentKind) {
		return "masked_gateway"
	}
	return "external"
}

// NormalizeSensitivityLevel validates and normalizes sensitivity values.
func NormalizeSensitivityLevel(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "normal", "standard", "default", "low", "普通", "常规":
		return SensitivityNormal, true
	case "high", "strict", "sensitive", "高", "高敏":
		return SensitivityHigh, true
	default:
		return "", false
	}
}

// NormalizeGovernancePaths trims and deduplicates file paths while preserving order.
func NormalizeGovernancePaths(raw []string) []string {
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, entry := range raw {
		for _, line := range strings.Split(entry, "\n") {
			p := strings.TrimSpace(line)
			if p == "" {
				continue
			}
			key := strings.ToLower(strings.ReplaceAll(p, "\\", "/"))
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, p)
		}
	}
	return out
}

// NormalizeSensitivityRules cleans and deduplicates wildcard/keyword rules.
func NormalizeSensitivityRules(raw []string) []string {
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, entry := range raw {
		for _, part := range strings.Split(entry, "\n") {
			r := strings.TrimSpace(part)
			if r == "" {
				continue
			}
			key := strings.ToLower(r)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, r)
		}
	}
	return out
}

func normalizeGovernanceConfig(cfg ProjectGovernanceConfig, rulesSpecified bool) ProjectGovernanceConfig {
	if !rulesSpecified && cfg.SensitivityRules == nil {
		cfg.SensitivityRules = append([]string(nil), DefaultSensitivityRules...)
	} else {
		cfg.SensitivityRules = NormalizeSensitivityRules(cfg.SensitivityRules)
	}
	projSens := make(map[string]string, len(cfg.ProjectSensitivity))
	for k, v := range cfg.ProjectSensitivity {
		cleanK := strings.TrimSpace(k)
		if cleanK == "" {
			continue
		}
		if norm, ok := NormalizeSensitivityLevel(v); ok && norm == SensitivityHigh {
			projSens[cleanK] = SensitivityHigh
		}
	}
	cfg.ProjectSensitivity = projSens

	projProfiles := make(map[string][]string, len(cfg.ProjectSharedProfiles))
	for k, v := range cfg.ProjectSharedProfiles {
		cleanK := strings.TrimSpace(k)
		paths := NormalizeGovernancePaths(v)
		if cleanK != "" && len(paths) > 0 {
			projProfiles[cleanK] = paths
		}
	}
	cfg.ProjectSharedProfiles = projProfiles

	tagProfiles := make(map[string][]string, len(cfg.TagSharedProfiles))
	for k, v := range cfg.TagSharedProfiles {
		tag := NormalizeProjectTag(k)
		paths := NormalizeGovernancePaths(v)
		if tag != "" && len(paths) > 0 {
			tagProfiles[tag] = paths
		}
	}
	cfg.TagSharedProfiles = tagProfiles

	if cfg.SharedProfileMaxChars <= 0 {
		cfg.SharedProfileMaxChars = DefaultSharedProfileMaxChars
	} else if cfg.SharedProfileMaxChars < MinSharedProfileMaxChars {
		cfg.SharedProfileMaxChars = MinSharedProfileMaxChars
	} else if cfg.SharedProfileMaxChars > MaxSharedProfileMaxChars {
		cfg.SharedProfileMaxChars = MaxSharedProfileMaxChars
	}
	agentMasked := make(map[string]bool, len(cfg.AgentMasked))
	for k, v := range cfg.AgentMasked {
		if ck := strings.TrimSpace(k); ck != "" {
			agentMasked[ck] = v
		}
	}
	cfg.AgentMasked = agentMasked
	cfg.SelfHostedModels = NormalizeSensitivityRules(cfg.SelfHostedModels)
	return cfg
}

func (s *Store) readProjectGovernanceLocked(ctx context.Context) (ProjectGovernanceConfig, error) {
	if s == nil {
		return DefaultProjectGovernanceConfig(), nil
	}
	pref, err := s.GetPreference(ctx, PrefProjectGovernance)
	if err != nil {
		return DefaultProjectGovernanceConfig(), err
	}
	if !pref.Exists || pref.Value == nil {
		return DefaultProjectGovernanceConfig(), nil
	}
	raw, err := json.Marshal(pref.Value)
	if err != nil {
		return DefaultProjectGovernanceConfig(), nil
	}
	var parsed ProjectGovernanceConfig
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return DefaultProjectGovernanceConfig(), nil
	}
	// Detect whether sensitivity_rules key was explicitly persisted (even if empty [])
	rawMap, _ := pref.Value.(map[string]any)
	_, hasRulesKey := rawMap["sensitivity_rules"]
	return normalizeGovernanceConfig(parsed, hasRulesKey), nil
}

// ReadProjectGovernance loads the current governance configuration.
func (s *Store) ReadProjectGovernance(ctx context.Context) (ProjectGovernanceConfig, error) {
	governanceMu.Lock()
	defer governanceMu.Unlock()
	return s.readProjectGovernanceLocked(ctx)
}

// SaveProjectGovernance validates and persists the complete governance configuration.
func (s *Store) SaveProjectGovernance(ctx context.Context, cfg ProjectGovernanceConfig) (ProjectGovernanceConfig, error) {
	governanceMu.Lock()
	defer governanceMu.Unlock()
	norm := normalizeGovernanceConfig(cfg, cfg.SensitivityRules != nil)
	if s == nil {
		return norm, nil
	}
	if err := s.SetPreference(ctx, PrefProjectGovernance, norm, true); err != nil {
		return ProjectGovernanceConfig{}, err
	}
	return norm, nil
}

// SetProjectGovernanceEntry updates project-level sensitivity and/or shared_profile_paths
// under both projectKey and wsKey for consistent matching across sidebar/API views.
func (s *Store) SetProjectGovernanceEntry(
	ctx context.Context,
	projectKey, sourceID, connID, workspace string,
	sensitivity *string,
	sharedProfilePaths *[]string,
) (ProjectGovernanceConfig, error) {
	governanceMu.Lock()
	defer governanceMu.Unlock()
	cfg, err := s.readProjectGovernanceLocked(ctx)
	if err != nil {
		return ProjectGovernanceConfig{}, err
	}
	wsKey := ProjectTagWorkspaceKey(sourceID, connID, workspace)
	keys := make([]string, 0, 2)
	if k := strings.TrimSpace(projectKey); k != "" {
		keys = append(keys, k)
	}
	if wsKey != "" {
		keys = append(keys, wsKey)
	}

	if sensitivity != nil {
		normLevel, ok := NormalizeSensitivityLevel(*sensitivity)
		if !ok {
			normLevel = SensitivityNormal
		}
		for _, k := range keys {
			if normLevel == SensitivityHigh {
				cfg.ProjectSensitivity[k] = SensitivityHigh
			} else {
				delete(cfg.ProjectSensitivity, k)
			}
		}
	}
	if sharedProfilePaths != nil {
		normPaths := NormalizeGovernancePaths(*sharedProfilePaths)
		for _, k := range keys {
			if len(normPaths) == 0 {
				delete(cfg.ProjectSharedProfiles, k)
			} else {
				cfg.ProjectSharedProfiles[k] = normPaths
			}
		}
	}
	norm := normalizeGovernanceConfig(cfg, true)
	if s != nil {
		if err := s.SetPreference(ctx, PrefProjectGovernance, norm, true); err != nil {
			return ProjectGovernanceConfig{}, err
		}
	}
	return norm, nil
}

// ResolveProjectSensitivity returns "high" or "normal" for a specific project.
func ResolveProjectSensitivity(cfg ProjectGovernanceConfig, projectKey, sourceID, connID, workspace string) string {
	if projectKey != "" && cfg.ProjectSensitivity[projectKey] == SensitivityHigh {
		return SensitivityHigh
	}
	if wsKey := ProjectTagWorkspaceKey(sourceID, connID, workspace); wsKey != "" && cfg.ProjectSensitivity[wsKey] == SensitivityHigh {
		return SensitivityHigh
	}
	return SensitivityNormal
}

// ResolveProjectOwnSharedProfiles returns shared_profile_paths configured directly on a project.
func ResolveProjectOwnSharedProfiles(cfg ProjectGovernanceConfig, projectKey, sourceID, connID, workspace string) []string {
	merged := make([]string, 0, 4)
	if projectKey != "" {
		merged = append(merged, cfg.ProjectSharedProfiles[projectKey]...)
	}
	if wsKey := ProjectTagWorkspaceKey(sourceID, connID, workspace); wsKey != "" {
		merged = append(merged, cfg.ProjectSharedProfiles[wsKey]...)
	}
	return NormalizeGovernancePaths(merged)
}

// ResolveSharedProfilePaths returns the merged, deduplicated list of shared profile paths
// for a project by combining tag-level bindings (e.g. tag "公司") and project-level bindings.
func ResolveSharedProfilePaths(cfg ProjectGovernanceConfig, projectKey, sourceID, connID, workspace string, tags []string) []string {
	merged := make([]string, 0, 6)
	for _, tag := range tags {
		normTag := NormalizeProjectTag(tag)
		if normTag == "" {
			continue
		}
		if paths, ok := cfg.TagSharedProfiles[normTag]; ok && len(paths) > 0 {
			merged = append(merged, paths...)
			continue
		}
		for cfgTag, paths := range cfg.TagSharedProfiles {
			if strings.EqualFold(cfgTag, normTag) && len(paths) > 0 {
				merged = append(merged, paths...)
				break
			}
		}
	}
	merged = append(merged, ResolveProjectOwnSharedProfiles(cfg, projectKey, sourceID, connID, workspace)...)
	return NormalizeGovernancePaths(merged)
}

// wildcardMatchRune performs case-insensitive glob matching over runes where
// '*' matches any rune sequence (including '/') and '?' matches any single rune.
func wildcardMatchRune(pattern, text []rune) bool {
	pi, ti := 0, 0
	starIdx := -1
	matchIdx := 0
	for ti < len(text) {
		if pi < len(pattern) && (pattern[pi] == '?' || pattern[pi] == text[ti]) {
			pi++
			ti++
		} else if pi < len(pattern) && pattern[pi] == '*' {
			starIdx = pi
			matchIdx = ti
			pi++
		} else if starIdx != -1 {
			pi = starIdx + 1
			matchIdx++
			ti = matchIdx
		} else {
			return false
		}
	}
	for pi < len(pattern) && pattern[pi] == '*' {
		pi++
	}
	return pi == len(pattern)
}

func ruleMatchesText(ruleRaw, inputRaw string) bool {
	rule := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(ruleRaw), "\\", "/"))
	input := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(inputRaw), "\\", "/"))
	if rule == "" || input == "" {
		return false
	}
	if !strings.ContainsAny(rule, "*?") {
		return strings.Contains(input, rule)
	}
	ruleRunes := []rune(rule)
	if wildcardMatchRune(ruleRunes, []rune(input)) {
		return true
	}
	// Also test against individual path segments so patterns like "*.pem" or "09_账号*" match basenames/folders.
	for _, seg := range strings.Split(input, "/") {
		seg = strings.TrimSpace(seg)
		if seg != "" && wildcardMatchRune(ruleRunes, []rune(seg)) {
			return true
		}
	}
	// Also test against whitespace-delimited tokens in prompts/text.
	for _, tok := range strings.Fields(input) {
		trimmed := strings.Trim(tok, "`\"'()[]{}<>.,;:!?，。；：！？（）【】《》")
		if trimmed != "" && wildcardMatchRune(ruleRunes, []rune(trimmed)) {
			return true
		}
	}
	return false
}

// MatchSensitivityRules evaluates wildcard/substring rules against all candidate inputs
// and returns the deduplicated list of matched rules.
func MatchSensitivityRules(rules []string, inputs ...string) []string {
	if len(rules) == 0 || len(inputs) == 0 {
		return nil
	}
	var matched []string
	seen := map[string]bool{}
	for _, rule := range rules {
		cleanRule := strings.TrimSpace(rule)
		if cleanRule == "" {
			continue
		}
		key := strings.ToLower(cleanRule)
		if seen[key] {
			continue
		}
		for _, inp := range inputs {
			if ruleMatchesText(cleanRule, inp) {
				seen[key] = true
				matched = append(matched, cleanRule)
				break
			}
		}
	}
	return matched
}

// EvaluateSensitivity checks both project-level sensitivity and global path/text rules.
func EvaluateSensitivity(
	cfg ProjectGovernanceConfig,
	projectKey, sourceID, connID, workspace, prompt string,
	extraPaths []string,
) SensitivityEval {
	var matched []string
	if ResolveProjectSensitivity(cfg, projectKey, sourceID, connID, workspace) == SensitivityHigh {
		matched = append(matched, "project:sensitivity=high")
	}
	inputs := make([]string, 0, 2+len(extraPaths))
	if strings.TrimSpace(workspace) != "" {
		inputs = append(inputs, workspace)
	}
	if strings.TrimSpace(prompt) != "" {
		inputs = append(inputs, prompt)
	}
	for _, p := range extraPaths {
		if strings.TrimSpace(p) != "" {
			inputs = append(inputs, p)
		}
	}
	if ruleHits := MatchSensitivityRules(cfg.SensitivityRules, inputs...); len(ruleHits) > 0 {
		matched = append(matched, ruleHits...)
	}
	if len(matched) > 0 {
		return SensitivityEval{
			Level:        SensitivityHigh,
			Hit:          true,
			MatchedRules: matched,
		}
	}
	return SensitivityEval{
		Level: SensitivityNormal,
		Hit:   false,
	}
}
