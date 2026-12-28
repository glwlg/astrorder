package state

import (
	"regexp"
	"strings"

	"astrorder.dev/mygo/internal/api"
)

// Exact 1:1 port of frontend/src/features/chat/antigravityModels.ts + SessionModelControl.tsx.

// EffortOption represents one canonical reasoning effort tier.
type EffortOption struct {
	Value string // low | medium | high | xhigh | max
	Label string // 低 | 中 | 高 | 超高 | 最高
}

// CanonicalEfforts defines the ordered reasoning effort levels matching composerMedia.ts.
var CanonicalEfforts = []EffortOption{
	{Value: "low", Label: "低"},
	{Value: "medium", Label: "中"},
	{Value: "high", Label: "高"},
	{Value: "xhigh", Label: "超高"},
	{Value: "max", Label: "最高"},
}

var (
	reModelEffortSuffix = regexp.MustCompile(`(?i)^(.+)-(xhigh|low|medium|high|max)$`)
	reLabelEffortSuffix = regexp.MustCompile(`(?i)^(.*?)\s*\((xhigh|low|medium|high|max)\)\s*$`)
)

// ModelVariant binds one reasoning effort level to a concrete backend ModelChoice.
type ModelVariant struct {
	Effort  string
	Label   string
	ModelID string
	Choice  api.ModelChoice
}

// ModelGroup represents a collapsed base model family (e.g. "Gemini Neon", "Claude Opus 5.5")
// combining its effort variants and optional remaining quota percentage.
type ModelGroup struct {
	Key            string
	Provider       string
	BaseModel      string
	BaseName       string
	Variants       []ModelVariant
	EffortLevels   []string
	DefaultVariant api.ModelChoice
	IsGrouped      bool
	QuotaPct       *float64
	QuotaStatus    string // healthy | tight | exhausted | ""
	QuotaLabel     string
}

// GroupModelsOptions configures GroupModelsWithOptions behavior.
type GroupModelsOptions struct {
	TreatAllAsAntigravity bool
}

// NormalizeEffort validates and lowercases an effort level, returning "" if unknown.
func NormalizeEffort(value string) string {
	lower := strings.ToLower(strings.TrimSpace(value))
	for _, e := range CanonicalEfforts {
		if e.Value == lower {
			return e.Value
		}
	}
	return ""
}

// EffortLabel returns the localized Chinese label ("低"/"中"/"高"/"超高"/"最高") for an effort value.
func EffortLabel(value string) string {
	norm := NormalizeEffort(value)
	for _, e := range CanonicalEfforts {
		if e.Value == norm {
			return e.Label
		}
	}
	return ""
}

func effortOrderIndex(value string) int {
	norm := NormalizeEffort(value)
	for i, e := range CanonicalEfforts {
		if e.Value == norm {
			return i
		}
	}
	return -1
}

// IsAntigravityProvider reports whether provider is an Antigravity provider ("antigravity" or "antigravity-ssh").
func IsAntigravityProvider(provider string) bool {
	lower := strings.ToLower(strings.TrimSpace(provider))
	return lower == "antigravity" || lower == "antigravity-ssh"
}

// ParseAntigravityModelID strips a trailing -low/-medium/-high/-xhigh/-max suffix from a model ID.
func ParseAntigravityModelID(modelID string) (baseModel string, effort string) {
	trimmed := strings.TrimSpace(modelID)
	if trimmed == "" {
		return "", ""
	}
	m := reModelEffortSuffix.FindStringSubmatch(trimmed)
	if len(m) != 3 {
		return trimmed, ""
	}
	return m[1], NormalizeEffort(m[2])
}

// ParseAntigravityModelChoice extracts baseModel, baseName, and effort from a ModelChoice.
func ParseAntigravityModelChoice(choice api.ModelChoice) (baseModel, baseName, effort string) {
	idBase, idEff := ParseAntigravityModelID(choice.Model)
	trimmedLabel := strings.TrimSpace(choice.Label)
	if trimmedLabel == "" {
		trimmedLabel = strings.TrimSpace(choice.Model)
	}
	labelMatch := reLabelEffortSuffix.FindStringSubmatch(trimmedLabel)
	labelEff := ""
	if len(labelMatch) == 3 {
		labelEff = NormalizeEffort(labelMatch[2])
	}
	effort = idEff
	if effort == "" {
		effort = labelEff
	}
	baseName = trimmedLabel
	if len(labelMatch) == 3 && (idEff == "" || idEff == labelEff) {
		if stripped := strings.TrimSpace(labelMatch[1]); stripped != "" {
			baseName = stripped
		}
	}
	return idBase, baseName, effort
}

// GroupModels collapses Antigravity effort variants (-low/-medium/-high/-xhigh/-max)
// into base model groups matching frontend/src/features/chat/antigravityModels.ts.
func GroupModels(choices []api.ModelChoice, quotas map[string]api.QuotaSummary) []ModelGroup {
	return GroupModelsWithOptions(choices, quotas, GroupModelsOptions{})
}

// GroupModelsWithOptions groups model choices with optional configuration.
func GroupModelsWithOptions(
	choices []api.ModelChoice,
	quotas map[string]api.QuotaSummary,
	opts GroupModelsOptions,
) []ModelGroup {
	if len(choices) == 0 {
		return nil
	}

	type bucket struct {
		index    int
		provider string
		baseID   string
		baseName string
		variants []struct {
			effort string
			choice api.ModelChoice
		}
	}

	result := make([]ModelGroup, 0, len(choices))
	byKey := make(map[string]*bucket)
	var bucketOrder []string

	for _, item := range choices {
		isAgy := opts.TreatAllAsAntigravity || IsAntigravityProvider(item.Provider)
		if !isAgy {
			g := ModelGroup{
				Key:            modelGroupKey(item.Provider, item.Model),
				Provider:       item.Provider,
				BaseModel:      item.Model,
				BaseName:       firstNonEmptyStr(item.Label, item.Model),
				DefaultVariant: item,
				IsGrouped:      false,
			}
			applyQuotaToGroup(&g, quotas)
			result = append(result, g)
			continue
		}

		baseModel, baseName, eff := ParseAntigravityModelChoice(item)
		if eff == "" {
			g := ModelGroup{
				Key:            modelGroupKey(item.Provider, item.Model),
				Provider:       item.Provider,
				BaseModel:      item.Model,
				BaseName:       firstNonEmptyStr(item.Label, item.Model),
				DefaultVariant: item,
				IsGrouped:      false,
			}
			applyQuotaToGroup(&g, quotas)
			result = append(result, g)
			continue
		}

		gKey := strings.ToLower(strings.TrimSpace(item.Provider)) + "::" + strings.ToLower(baseModel)
		b, ok := byKey[gKey]
		if !ok {
			b = &bucket{
				index:    len(result),
				provider: item.Provider,
				baseID:   baseModel,
				baseName: baseName,
			}
			byKey[gKey] = b
			bucketOrder = append(bucketOrder, gKey)
			result = append(result, ModelGroup{
				Key:            modelGroupKey(item.Provider, baseModel),
				Provider:       item.Provider,
				BaseModel:      baseModel,
				BaseName:       baseName,
				DefaultVariant: item,
			})
		}
		b.variants = append(b.variants, struct {
			effort string
			choice api.ModelChoice
		}{effort: eff, choice: item})
	}

	for _, gKey := range bucketOrder {
		b := byKey[gKey]
		unique := make(map[string]api.ModelChoice, len(b.variants))
		for _, v := range b.variants {
			if v.effort != "" {
				if _, exists := unique[v.effort]; !exists {
					unique[v.effort] = v.choice
				}
			}
		}
		ordered := make([]ModelVariant, 0, len(unique))
		levels := make([]string, 0, len(unique))
		for _, e := range CanonicalEfforts {
			if ch, ok := unique[e.Value]; ok {
				ordered = append(ordered, ModelVariant{
					Effort:  e.Value,
					Label:   e.Label,
					ModelID: ch.Model,
					Choice:  ch,
				})
				levels = append(levels, e.Value)
			}
		}

		if len(ordered) <= 1 {
			single := b.variants[0].choice
			g := ModelGroup{
				Key:            modelGroupKey(single.Provider, single.Model),
				Provider:       single.Provider,
				BaseModel:      b.baseID,
				BaseName:       firstNonEmptyStr(single.Label, single.Model),
				Variants:       ordered,
				EffortLevels:   levels,
				DefaultVariant: single,
				IsGrouped:      false,
			}
			applyQuotaToGroup(&g, quotas)
			result[b.index] = g
			continue
		}

		def := b.variants[0].choice
		if ch, ok := unique["high"]; ok {
			def = ch
		} else if ch, ok := unique["medium"]; ok {
			def = ch
		}
		g := ModelGroup{
			Key:            modelGroupKey(b.provider, b.baseID),
			Provider:       b.provider,
			BaseModel:      b.baseID,
			BaseName:       b.baseName,
			Variants:       ordered,
			EffortLevels:   levels,
			DefaultVariant: def,
			IsGrouped:      true,
		}
		applyQuotaToGroup(&g, quotas)
		result[b.index] = g
	}

	return result
}

func modelGroupKey(provider, model string) string {
	return provider + "::" + model
}

func applyQuotaToGroup(g *ModelGroup, quotas map[string]api.QuotaSummary) {
	if len(quotas) == 0 {
		return
	}
	candidates := []string{
		g.DefaultVariant.Model,
		g.BaseModel,
	}
	if g.Provider != "" {
		candidates = append([]string{
			g.Provider + "/" + g.DefaultVariant.Model,
			g.Provider + "/" + g.BaseModel,
		}, candidates...)
	}
	for _, key := range candidates {
		if q, ok := quotas[key]; ok {
			pct := q.RemainingPct
			g.QuotaPct = &pct
			g.QuotaStatus = q.Status
			g.QuotaLabel = q.Label
			return
		}
	}
}

// FindModelGroup locates the ModelGroup owning provider + modelID.
func FindModelGroup(groups []ModelGroup, provider, modelID string) *ModelGroup {
	if strings.TrimSpace(modelID) == "" {
		return nil
	}
	for i := range groups {
		g := &groups[i]
		if g.Provider != provider {
			continue
		}
		if g.DefaultVariant.Model == modelID || g.BaseModel == modelID {
			return g
		}
		for _, v := range g.Variants {
			if v.ModelID == modelID || v.Choice.Model == modelID {
				return g
			}
		}
	}
	return nil
}

// ResolveModelID resolves the concrete (provider, modelID, resolvedEffort) for a ModelGroup
// and preferred effort, implementing the exact nearest-effort tie-breaker from antigravityModels.ts
// (closest canonical distance; on a tie, prefers the higher effort tier).
func ResolveModelID(group ModelGroup, effort string) (provider, modelID, resolvedEffort string) {
	if len(group.Variants) == 0 {
		return group.DefaultVariant.Provider, group.DefaultVariant.Model, NormalizeEffort(effort)
	}
	wanted := NormalizeEffort(effort)
	if wanted == "" {
		_, _, defEff := ParseAntigravityModelChoice(group.DefaultVariant)
		return group.DefaultVariant.Provider, group.DefaultVariant.Model, defEff
	}
	for _, v := range group.Variants {
		if v.Effort == wanted {
			return v.Choice.Provider, v.Choice.Model, v.Effort
		}
	}
	wantedIdx := effortOrderIndex(wanted)
	best := group.Variants[0]
	bestIdx := effortOrderIndex(best.Effort)
	bestDist := absInt(bestIdx - wantedIdx)
	for _, cand := range group.Variants[1:] {
		candIdx := effortOrderIndex(cand.Effort)
		dist := absInt(candIdx - wantedIdx)
		if dist < bestDist || (dist == bestDist && candIdx > bestIdx) {
			best = cand
			bestIdx = candIdx
			bestDist = dist
		}
	}
	return best.Choice.Provider, best.Choice.Model, best.Effort
}

// AvailableEffortsForModel returns the effort options selectable for the active model.
func AvailableEffortsForModel(group *ModelGroup, supportedEfforts []string) []EffortOption {
	if group != nil && group.IsGrouped && len(group.Variants) > 1 {
		out := make([]EffortOption, 0, len(group.Variants))
		for _, v := range group.Variants {
			out = append(out, EffortOption{Value: v.Effort, Label: v.Label})
		}
		return out
	}
	if len(supportedEfforts) > 0 {
		allowed := make(map[string]bool, len(supportedEfforts))
		for _, s := range supportedEfforts {
			allowed[strings.ToLower(strings.TrimSpace(s))] = true
		}
		var filtered []EffortOption
		for _, e := range CanonicalEfforts {
			if allowed[e.Value] {
				filtered = append(filtered, e)
			}
		}
		if len(filtered) > 0 {
			return filtered
		}
	}
	out := make([]EffortOption, len(CanonicalEfforts))
	copy(out, CanonicalEfforts)
	return out
}

// FormatModelTriggerLabel formats the compact pill trigger label (e.g. "Gemini Neon · 超高").
func FormatModelTriggerLabel(groups []ModelGroup, provider, modelID, effort string) string {
	g := FindModelGroup(groups, provider, modelID)
	eff := NormalizeEffort(effort)
	if eff == "" && IsAntigravityProvider(provider) {
		_, eff = ParseAntigravityModelID(modelID)
	}
	if g != nil {
		if lab := EffortLabel(eff); lab != "" {
			return g.BaseName + " · " + lab
		}
		return g.BaseName
	}
	trimmed := strings.TrimSpace(modelID)
	if trimmed == "" {
		return "选择模型"
	}
	if idx := strings.Index(trimmed, "/"); idx >= 0 {
		trimmed = trimmed[idx+1:]
	}
	if IsAntigravityProvider(provider) {
		base, parsed := ParseAntigravityModelID(trimmed)
		if parsed != "" {
			trimmed = base
			if eff == "" {
				eff = parsed
			}
		}
	}
	if lab := EffortLabel(eff); lab != "" {
		return trimmed + " · " + lab
	}
	return trimmed
}

func firstNonEmptyStr(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return strings.TrimSpace(a)
	}
	return strings.TrimSpace(b)
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
