package store

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
)

const (
	PrefProjectTags             = "projects:tags"
	OfficeWorkspaceModePluginID = "office-workspace-mode"
	OfficeTagLabel              = "办公"
)

var projectTagsMu sync.Mutex

// OfficeModeRegistry mirrors frontend officeWorkspaceMode.ts registry stored under
// plugins:config["office-workspace-mode"]["projects"].
type OfficeModeRegistry struct {
	Keys       []string `json:"keys"`
	Workspaces []string `json:"workspaces"`
}

func normalizeOfficeWorkspacePath(raw string) string {
	norm := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"), "/")
	if strings.HasPrefix(norm, "//?/") && len(norm) >= 6 && norm[5] == ':' {
		norm = norm[4:]
	}
	return strings.ToLower(norm)
}

// NormalizeProjectTag normalizes a single tag string (mapping office aliases to "办公").
func NormalizeProjectTag(raw string) string {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return ""
	}
	switch strings.ToLower(clean) {
	case "office", "office-mode", "办公", "办公空间":
		return OfficeTagLabel
	default:
		return clean
	}
}

// NormalizeProjectTags cleans and deduplicates a list of project tags.
func NormalizeProjectTags(raw []string) []string {
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, entry := range raw {
		for _, part := range strings.Split(entry, ",") {
			tag := NormalizeProjectTag(part)
			if tag == "" {
				continue
			}
			key := strings.ToLower(tag)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, tag)
		}
	}
	return out
}

// HasOfficeTag reports whether the normalized tag list contains the canonical "办公" tag.
func HasOfficeTag(tags []string) bool {
	for _, t := range tags {
		if NormalizeProjectTag(t) == OfficeTagLabel {
			return true
		}
	}
	return false
}

// ProjectTagWorkspaceKey builds the stable machine-scoped workspace lookup key.
func ProjectTagWorkspaceKey(sourceID, connID, workspace string) string {
	normWS := NormalizeWorkspaceMatchKey(workspace)
	if normWS == "" {
		return ""
	}
	return "ws:" + MachineScope(connID, sourceID) + "::" + strings.ToLower(normWS)
}

func (s *Store) readOfficeModeRegistryLocked(ctx context.Context) OfficeModeRegistry {
	reg := OfficeModeRegistry{Keys: []string{}, Workspaces: []string{}}
	if s == nil {
		return reg
	}
	pref, err := s.GetPreference(ctx, PrefPluginsConfig)
	if err != nil || !pref.Exists || pref.Value == nil {
		return reg
	}
	all, ok := pref.Value.(map[string]any)
	if !ok {
		return reg
	}
	modCfg, ok := all[OfficeWorkspaceModePluginID].(map[string]any)
	if !ok {
		return reg
	}
	rawProj, ok := modCfg["projects"]
	if !ok || rawProj == nil {
		return reg
	}
	b, err := json.Marshal(rawProj)
	if err != nil {
		return reg
	}
	var parsed OfficeModeRegistry
	if err := json.Unmarshal(b, &parsed); err != nil {
		return reg
	}
	seenK := map[string]bool{}
	for _, k := range parsed.Keys {
		k = strings.TrimSpace(k)
		if k != "" && !seenK[k] {
			seenK[k] = true
			reg.Keys = append(reg.Keys, k)
		}
	}
	seenW := map[string]bool{}
	for _, w := range parsed.Workspaces {
		nw := normalizeOfficeWorkspacePath(w)
		if nw != "" && !seenW[nw] {
			seenW[nw] = true
			reg.Workspaces = append(reg.Workspaces, nw)
		}
	}
	return reg
}

func (s *Store) readProjectTagsMapLocked(ctx context.Context) map[string][]string {
	out := map[string][]string{}
	if s == nil {
		return out
	}
	pref, err := s.GetPreference(ctx, PrefProjectTags)
	if err != nil || !pref.Exists || pref.Value == nil {
		return out
	}
	b, err := json.Marshal(pref.Value)
	if err != nil {
		return out
	}
	var raw map[string][]string
	if err := json.Unmarshal(b, &raw); err != nil {
		return out
	}
	for k, v := range raw {
		if clean := strings.TrimSpace(k); clean != "" {
			out[clean] = NormalizeProjectTags(v)
		}
	}
	return out
}

// ReadAllProjectTags returns the custom project tags map and the UI office-workspace-mode registry.
func (s *Store) ReadAllProjectTags(ctx context.Context) (map[string][]string, OfficeModeRegistry, error) {
	projectTagsMu.Lock()
	defer projectTagsMu.Unlock()
	return s.readProjectTagsMapLocked(ctx), s.readOfficeModeRegistryLocked(ctx), nil
}

// ResolveProjectTags merges custom project tags with UI office-workspace-mode state.
func ResolveProjectTags(tagsMap map[string][]string, officeReg OfficeModeRegistry, projectKey, projectID, sourceID, connID, workspace string) ([]string, bool) {
	merged := make([]string, 0, 4)
	if projectKey != "" {
		merged = append(merged, tagsMap[projectKey]...)
	}
	if wsKey := ProjectTagWorkspaceKey(sourceID, connID, workspace); wsKey != "" {
		merged = append(merged, tagsMap[wsKey]...)
	}
	tags := NormalizeProjectTags(merged)

	inOffice := HasOfficeTag(tags)
	if !inOffice {
		normWS := normalizeOfficeWorkspacePath(workspace)
		for _, k := range officeReg.Keys {
			if (projectKey != "" && k == projectKey) ||
				(projectID != "" && (k == projectID || strings.HasSuffix(k, "\x00"+projectID))) {
				inOffice = true
				break
			}
		}
		if !inOffice && normWS != "" {
			for _, w := range officeReg.Workspaces {
				if w == normWS {
					inOffice = true
					break
				}
			}
		}
	}
	if inOffice && !HasOfficeTag(tags) {
		tags = append([]string{OfficeTagLabel}, tags...)
	}
	return tags, inOffice
}

// SetProjectTags persists a project's tag set and bidirectionally synchronizes the
// UI office-workspace-mode ("办公") registry under plugins:config.
func (s *Store) SetProjectTags(ctx context.Context, projectKey, projectID, sourceID, connID, workspace string, tags []string) ([]string, bool, bool, error) {
	if s == nil {
		return []string{}, false, false, nil
	}
	projectTagsMu.Lock()
	defer projectTagsMu.Unlock()

	normTags := NormalizeProjectTags(tags)
	wantOffice := HasOfficeTag(normTags)

	tagsMap := s.readProjectTagsMapLocked(ctx)
	wsKey := ProjectTagWorkspaceKey(sourceID, connID, workspace)
	if len(normTags) == 0 {
		if projectKey != "" {
			delete(tagsMap, projectKey)
		}
		if wsKey != "" {
			delete(tagsMap, wsKey)
		}
	} else {
		if projectKey != "" {
			tagsMap[projectKey] = normTags
		}
		if wsKey != "" {
			tagsMap[wsKey] = normTags
		}
	}
	if err := s.SetPreference(ctx, PrefProjectTags, tagsMap, true); err != nil {
		return nil, false, false, err
	}

	officeReg := s.readOfficeModeRegistryLocked(ctx)
	normWS := normalizeOfficeWorkspacePath(workspace)

	hasKey := func(list []string, target string) bool {
		if target == "" {
			return false
		}
		for _, v := range list {
			if v == target {
				return true
			}
		}
		return false
	}
	removeKey := func(list []string, match func(string) bool) ([]string, bool) {
		next := make([]string, 0, len(list))
		removed := false
		for _, v := range list {
			if match(v) {
				removed = true
				continue
			}
			next = append(next, v)
		}
		return next, removed
	}

	officeChanged := false
	if wantOffice {
		if projectKey != "" && !hasKey(officeReg.Keys, projectKey) {
			officeReg.Keys = append(officeReg.Keys, projectKey)
			officeChanged = true
		}
		if normWS != "" && !hasKey(officeReg.Workspaces, normWS) {
			officeReg.Workspaces = append(officeReg.Workspaces, normWS)
			officeChanged = true
		}
	} else {
		var r1, r2 bool
		officeReg.Keys, r1 = removeKey(officeReg.Keys, func(k string) bool {
			return (projectKey != "" && k == projectKey) ||
				(projectID != "" && (k == projectID || strings.HasSuffix(k, "\x00"+projectID)))
		})
		officeReg.Workspaces, r2 = removeKey(officeReg.Workspaces, func(w string) bool {
			return normWS != "" && w == normWS
		})
		officeChanged = r1 || r2
	}

	if officeChanged {
		payload := map[string]any{
			"keys":       officeReg.Keys,
			"workspaces": officeReg.Workspaces,
		}
		if err := s.SavePluginConfigValue(ctx, OfficeWorkspaceModePluginID, "projects", payload); err != nil {
			return nil, false, false, err
		}
	}
	return normTags, wantOffice, officeChanged, nil
}
