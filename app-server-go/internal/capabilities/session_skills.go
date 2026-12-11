package capabilities

import (
	"context"
	"encoding/json"
	"path"
	"sort"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/capabilities/officialskills"
	"astrorder.dev/app-server/internal/envtarget"
)

const (
	sessionSkillsFreshTTL      = 60 * time.Second
	sessionSkillsStaleTTL      = 10 * time.Minute
	sessionSkillsFlightTimeout = 20 * time.Second
)

type sessionSkillsCacheEntry struct {
	freshUntil time.Time
	staleUntil time.Time
	response   *SessionSkillsResponse
}

type sessionSkillsFlight struct {
	done chan struct{}
	resp *SessionSkillsResponse
	err  error
}

// SessionSkillsRequest identifies the active chat session context so the
// composer skill picker can discover workspace + target-machine skills and
// rank the user's own skills first.
type SessionSkillsRequest struct {
	AgentID      string
	AgentKind    string
	ConnectionID string
	Workspace    string
	Refresh      bool
}

// SessionSkill is a composer-facing skill item with explicit origin and
// priority metadata so user skills always sort ahead of official/plugin/system skills.
type SessionSkill struct {
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name,omitempty"`
	Description string   `json:"description"`
	Path        string   `json:"path,omitempty"`
	Scope       string   `json:"scope"`
	Origin      string   `json:"origin"` // workspace | user | official | plugin | system
	IsUser      bool     `json:"is_user"`
	Tier        int      `json:"tier"` // 0=workspace, 1=user-custom, 2=user-installed, 3=official/plugin, 4=system
	Source      string   `json:"source,omitempty"`
	PluginID    string   `json:"plugin_id,omitempty"`
	Agents      []string `json:"agents,omitempty"`
}

// SessionSkillsResponse is returned by GET /api/v1/skills/session.
type SessionSkillsResponse struct {
	TargetID    string         `json:"target_id"`
	AgentFamily string         `json:"agent_family,omitempty"`
	Workspace   string         `json:"workspace,omitempty"`
	Items       []SessionSkill `json:"items"`
}

func normalizeSkillAgentFamily(kind string) string {
	k := strings.ToLower(strings.TrimSpace(kind))
	k = strings.TrimSuffix(k, "-ssh")
	switch k {
	case "codex", "antigravity", "hermes", "grok":
		return k
	default:
		return ""
	}
}

func isSystemSkillPath(p string) bool {
	norm := strings.ToLower(strings.ReplaceAll(p, "\\", "/"))
	return strings.Contains(norm, "/.system/") || strings.Contains(norm, "/builtin/skills/")
}

func isOfficialSkillName(name string) bool {
	clean := strings.ToLower(strings.TrimSpace(name))
	if clean == "" {
		return false
	}
	if _, ok := officialskills.GetOfficialSkill(clean); ok {
		return true
	}
	return clean == "astrorder" || strings.HasPrefix(clean, "astrorder-")
}

func officialSkillDisplayName(name string) string {
	if sk, ok := officialskills.GetOfficialSkill(name); ok && strings.TrimSpace(sk.DisplayName) != "" {
		return strings.TrimSpace(sk.DisplayName)
	}
	return ""
}

func cloneSessionSkillsResponse(src *SessionSkillsResponse) *SessionSkillsResponse {
	if src == nil {
		return nil
	}
	items := make([]SessionSkill, len(src.Items))
	copy(items, src.Items)
	return &SessionSkillsResponse{
		TargetID:    src.TargetID,
		AgentFamily: src.AgentFamily,
		Workspace:   src.Workspace,
		Items:       items,
	}
}

type sessionSkillScanRoot struct {
	dir    string
	kind   string // workspace | global | shared | agy-plugins
	agent  string
}

func buildSessionSkillScanRoots(p envtarget.Paths, agentFamily, ws string) []sessionSkillScanRoot {
	roots := make([]sessionSkillScanRoot, 0, 10)
	seen := map[string]bool{}
	add := func(dir, kind, agent string) {
		clean := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(dir), "\\", "/"), "/")
		if clean == "" || seen[clean] {
			return
		}
		seen[clean] = true
		roots = append(roots, sessionSkillScanRoot{dir: clean, kind: kind, agent: agent})
	}

	if ws != "" {
		add(ws+"/.agents/skills", "workspace", "")
		add(ws+"/.codex/skills", "workspace", "codex")
		add(ws+"/.gemini/skills", "workspace", "antigravity")
		add(ws+"/.claude/skills", "workspace", "")
		add(ws+"/.cursor/skills", "workspace", "")
	}

	agyRoot := antigravityConfigRoot(p)
	switch agentFamily {
	case "codex":
		if p.Codex != "" {
			add(p.Codex+"/skills", "global", "codex")
			add(pluginPackRoot(p.Codex, "codex")+"/skills", "plugin-pack", "codex")
		}
		if p.Agents != "" {
			add(p.Agents+"/skills", "shared", "")
		}
	case "antigravity":
		if agyRoot != "" {
			add(agyRoot+"/skills", "global", "antigravity")
			add(agyRoot+"/plugins", "agy-plugins", "antigravity")
		}
		if p.Agents != "" {
			add(p.Agents+"/skills", "shared", "")
		}
	case "hermes":
		if p.Hermes != "" {
			add(p.Hermes+"/skills", "global", "hermes")
			add(pluginPackRoot(p.Hermes, "hermes")+"/skills", "plugin-pack", "hermes")
		}
		if p.Agents != "" {
			add(p.Agents+"/skills", "shared", "")
		}
	case "grok":
		if p.Grok != "" {
			add(p.Grok+"/skills", "global", "grok")
		}
		if p.Agents != "" {
			add(p.Agents+"/skills", "shared", "")
		}
	default:
		if p.Codex != "" {
			add(p.Codex+"/skills", "global", "codex")
			add(pluginPackRoot(p.Codex, "codex")+"/skills", "plugin-pack", "codex")
		}
		if agyRoot != "" {
			add(agyRoot+"/skills", "global", "antigravity")
			add(agyRoot+"/plugins", "agy-plugins", "antigravity")
		}
		if p.Hermes != "" {
			add(p.Hermes+"/skills", "global", "hermes")
			add(pluginPackRoot(p.Hermes, "hermes")+"/skills", "plugin-pack", "hermes")
		}
		if p.Grok != "" {
			add(p.Grok+"/skills", "global", "grok")
		}
		if p.Agents != "" {
			add(p.Agents+"/skills", "shared", "")
		}
	}
	return roots
}

// SessionSkills discovers skills available to a chat session (both workspace-local
// and target-machine global skills) using batched filesystem calls (at most 2 remote
// round-trips on a cold cache) and short-TTL caching so both Codex and remote/WSL
// Antigravity pickers open instantaneously.
func (s *Service) SessionSkills(ctx context.Context, req SessionSkillsRequest) (*SessionSkillsResponse, error) {
	targetID := strings.TrimSpace(req.ConnectionID)
	agentKind := strings.TrimSpace(req.AgentKind)

	if agentID := strings.TrimSpace(req.AgentID); agentID != "" && s.Agents != nil {
		if a, err := s.Agents.GetAgent(ctx, agentID); err == nil && a != nil {
			if agentKind == "" {
				if v, ok := a["kind"].(string); ok {
					agentKind = strings.TrimSpace(v)
				}
			}
			if targetID == "" {
				if v, ok := a["connection_id"].(string); ok {
					targetID = strings.TrimSpace(v)
				}
			}
		}
	}
	if targetID == "" {
		targetID = "local"
	}
	agentFamily := normalizeSkillAgentFamily(agentKind)
	ws := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(req.Workspace), "\\", "/"), "/")

	cacheKey := targetID + "\x00" + agentFamily + "\x00" + ws
	now := time.Now()
	var (
		hasStale   bool
		staleResp  *SessionSkillsResponse
		joinFlight *sessionSkillsFlight
		ownFlight  *sessionSkillsFlight
		bgFlight   *sessionSkillsFlight
	)
	s.sessionSkillsMu.Lock()
	if entry, ok := s.sessionSkillsCache[cacheKey]; ok && entry.response != nil && now.Before(entry.staleUntil) {
		hasStale = true
		staleResp = cloneSessionSkillsResponse(entry.response)
		if !req.Refresh {
			if !now.Before(entry.freshUntil) {
				if s.sessionSkillsFlights == nil {
					s.sessionSkillsFlights = make(map[string]*sessionSkillsFlight)
				}
				if _, running := s.sessionSkillsFlights[cacheKey]; !running {
					bgFlight = &sessionSkillsFlight{done: make(chan struct{})}
					s.sessionSkillsFlights[cacheKey] = bgFlight
				}
			}
			s.sessionSkillsMu.Unlock()
			if bgFlight != nil {
				go s.runSessionSkillsFlight(cacheKey, targetID, agentFamily, ws, bgFlight)
			}
			return staleResp, nil
		}
	}
	if s.sessionSkillsFlights == nil {
		s.sessionSkillsFlights = make(map[string]*sessionSkillsFlight)
	}
	if existing, ok := s.sessionSkillsFlights[cacheKey]; ok && !req.Refresh {
		joinFlight = existing
	} else {
		ownFlight = &sessionSkillsFlight{done: make(chan struct{})}
		s.sessionSkillsFlights[cacheKey] = ownFlight
	}
	s.sessionSkillsMu.Unlock()

	if ownFlight != nil {
		go s.runSessionSkillsFlight(cacheKey, targetID, agentFamily, ws, ownFlight)
		joinFlight = ownFlight
	}
	select {
	case <-joinFlight.done:
		if joinFlight.err != nil {
			if hasStale && staleResp != nil {
				return staleResp, nil
			}
			return nil, joinFlight.err
		}
		return cloneSessionSkillsResponse(joinFlight.resp), nil
	case <-ctx.Done():
		if hasStale && staleResp != nil {
			return staleResp, nil
		}
		return nil, ctx.Err()
	}
}

func (s *Service) runSessionSkillsFlight(cacheKey, targetID, agentFamily, ws string, flight *sessionSkillsFlight) {
	runCtx, cancel := context.WithTimeout(context.Background(), sessionSkillsFlightTimeout)
	defer cancel()
	resp, err := s.computeSessionSkills(runCtx, targetID, agentFamily, ws)
	completedAt := time.Now()
	s.sessionSkillsMu.Lock()
	if s.sessionSkillsFlights[cacheKey] == flight {
		delete(s.sessionSkillsFlights, cacheKey)
	}
	if err == nil && resp != nil {
		if s.sessionSkillsCache == nil {
			s.sessionSkillsCache = make(map[string]sessionSkillsCacheEntry)
		}
		s.sessionSkillsCache[cacheKey] = sessionSkillsCacheEntry{
			freshUntil: completedAt.Add(sessionSkillsFreshTTL),
			staleUntil: completedAt.Add(sessionSkillsStaleTTL),
			response:   cloneSessionSkillsResponse(resp),
		}
	}
	flight.resp = resp
	flight.err = err
	close(flight.done)
	s.sessionSkillsMu.Unlock()
}

func (s *Service) computeSessionSkills(ctx context.Context, targetID, agentFamily, ws string) (*SessionSkillsResponse, error) {

	env, err := s.open(ctx, targetID)
	if err != nil {
		return nil, err
	}
	paths, err := env.Paths(ctx)
	if err != nil {
		return nil, err
	}

	scanRoots := buildSessionSkillScanRoots(paths, agentFamily, ws)
	findDirs := make([]string, 0, len(scanRoots))
	for _, r := range scanRoots {
		findDirs = append(findDirs, r.dir)
	}

	// Batched round-trip #1: find every SKILL.md across workspace + target agent skill roots + agy plugins.
	found, err := env.Find(ctx, findDirs, "SKILL.md", 5, 40)
	if err != nil {
		return nil, err
	}

	type classifiedHit struct {
		hit        envtarget.Found
		root       sessionSkillScanRoot
		dir        string
		pluginName string
	}
	classified := make([]classifiedHit, 0, len(found))
	batchReadFiles := make([]string, 0, len(found)+4)
	seenRead := map[string]bool{}
	queueRead := func(file string) {
		if file != "" && !seenRead[file] {
			seenRead[file] = true
			batchReadFiles = append(batchReadFiles, file)
		}
	}
	lockFile := ""
	if paths.Agents != "" {
		lockFile = paths.Agents + "/.skill-lock.json"
		queueRead(lockFile)
	}
	agyCfgFile := ""
	if agentFamily == "" || agentFamily == "antigravity" {
		agyCfgFile = antigravityConfigFile(paths)
		queueRead(agyCfgFile)
	}

	agyPluginsFound := map[string]bool{}
	for _, hit := range found {
		var matched *sessionSkillScanRoot
		for i := range scanRoots {
			if strings.HasPrefix(hit.Path, scanRoots[i].dir+"/") && (matched == nil || len(scanRoots[i].dir) > len(matched.dir)) {
				matched = &scanRoots[i]
			}
		}
		if matched == nil {
			continue
		}
		rel := strings.TrimPrefix(hit.Path, matched.dir+"/")
		if matched.kind == "agy-plugins" {
			// Expect <pluginDir>/skills/<...>/SKILL.md
			parts := strings.Split(rel, "/")
			if len(parts) < 3 || parts[1] != "skills" || strings.HasPrefix(parts[0], ".") {
				continue
			}
			if hiddenSegment(strings.Join(parts[2:], "/")) {
				continue
			}
			pluginName := parts[0]
			agyPluginsFound[pluginName] = true
			base := matched.dir + "/" + pluginName
			queueRead(base + "/plugin.json")
			queueRead(base + "/.antigravity-plugin/plugin.json")
			queueRead(base + "/.gemini-plugin/plugin.json")
			classified = append(classified, classifiedHit{hit: hit, root: *matched, dir: path.Dir(hit.Path), pluginName: pluginName})
			continue
		}
		if hiddenSegment(rel) {
			continue
		}
		dir := path.Dir(hit.Path)
		if matched.kind == "global" || matched.kind == "shared" {
			queueRead(path.Join(dir, officialManifestFile))
		} else if matched.kind == "plugin-pack" {
			queueRead(path.Join(path.Dir(matched.dir), officialManifestFile))
		}
		classified = append(classified, classifiedHit{hit: hit, root: *matched, dir: dir})
	}

	// Batched round-trip #2: read lockfile, agy config, plugin manifests, and official skill manifests in one shot.
	readMap, _ := env.ReadMany(ctx, batchReadFiles)

	lockedSkills := map[string]any{}
	if lockFile != "" && len(readMap[lockFile]) > 0 {
		var lockDoc map[string]any
		if json.Unmarshal(stripBOM(readMap[lockFile]), &lockDoc) == nil {
			lockedSkills = asMap(lockDoc["skills"])
		}
	}

	agyPluginOverrides := map[string]any{}
	if agyCfgFile != "" && len(readMap[agyCfgFile]) > 0 {
		if cfg, parseErr := parseJSONMap(stripBOM(readMap[agyCfgFile])); parseErr == nil {
			agyPluginOverrides = asMap(cfg["plugins"])
		}
	}

	// Determine disabled Antigravity plugins
	disabledAgyPlugins := map[string]bool{}
	agyPluginsDir := antigravityConfigRoot(paths) + "/plugins"
	for pluginName := range agyPluginsFound {
		base := agyPluginsDir + "/" + pluginName
		enabled := true
		for _, cand := range []string{base + "/plugin.json", base + "/.antigravity-plugin/plugin.json", base + "/.gemini-plugin/plugin.json"} {
			if raw := readMap[cand]; len(raw) > 0 {
				if manifest, parseErr := parseJSONMap(stripBOM(raw)); parseErr == nil {
					enabled = !asBool(manifest["disabled"], false)
					break
				}
			}
		}
		if override := asMap(agyPluginOverrides[pluginName]); override != nil {
			if _, hasEnabled := override["enabled"]; hasEnabled {
				enabled = asBool(override["enabled"], enabled)
			}
		}
		if !enabled {
			disabledAgyPlugins[pluginName] = true
		}
	}

	pluginSkillMeta := map[string]PluginSkill{}
	for _, ps := range s.pluginSkills(ctx) {
		key := strings.ToLower(strings.TrimSpace(ps.Name))
		if key != "" {
			pluginSkillMeta[key] = ps
		}
	}

	byKey := map[string]SessionSkill{}
	addCandidate := func(cand SessionSkill) {
		key := strings.ToLower(strings.TrimSpace(cand.Name))
		if key == "" {
			return
		}
		existing, exists := byKey[key]
		if !exists {
			byKey[key] = cand
			return
		}
		if cand.Tier < existing.Tier {
			if cand.Description == "" {
				cand.Description = existing.Description
			}
			if cand.DisplayName == "" {
				cand.DisplayName = existing.DisplayName
			}
			byKey[key] = cand
			return
		}
		if existing.Description == "" && cand.Description != "" {
			existing.Description = cand.Description
		}
		if existing.DisplayName == "" && cand.DisplayName != "" {
			existing.DisplayName = cand.DisplayName
		}
		byKey[key] = existing
	}

	for _, entry := range classified {
		name, desc := parseFrontMatter(entry.hit.Head, path.Base(entry.dir))
		name = strings.TrimSpace(name)
		desc = strings.TrimSpace(desc)
		if name == "" {
			continue
		}

		if entry.root.kind == "workspace" {
			addCandidate(SessionSkill{
				Name:        name,
				Description: desc,
				Path:        entry.hit.Path,
				Scope:       "workspace",
				Origin:      "workspace",
				IsUser:      true,
				Tier:        0,
				Source:      "workspace",
			})
			continue
		}

		if entry.root.kind == "agy-plugins" {
			if disabledAgyPlugins[entry.pluginName] {
				continue
			}
			if entry.pluginName == astrorderPluginPackName {
				// Classify Astrorder's unified plugin pack skills identically to official/plugin skills.
				nameKey := strings.ToLower(name)
				ps, isEnabledPluginSkill := pluginSkillMeta[nameKey]
				origin, source, displayName, pluginID := "official", "astrorder-installed", "", ""
				if isEnabledPluginSkill {
					origin, source, displayName, pluginID = "plugin", "astrorder-plugin-installed", strings.TrimSpace(ps.DisplayName), strings.TrimSpace(ps.PluginID)
					if desc == "" {
						desc = strings.TrimSpace(ps.Description)
					}
				} else if sk, ok := officialskills.GetOfficialSkill(name); ok {
					displayName = sk.DisplayName
					if desc == "" {
						desc = sk.Description
					}
				}
				addCandidate(SessionSkill{
					Name:        name,
					DisplayName: displayName,
					Description: desc,
					Path:        entry.hit.Path,
					Scope:       "global",
					Origin:      origin,
					IsUser:      false,
					Tier:        3,
					Source:      source,
					PluginID:    pluginID,
					Agents:      []string{"antigravity"},
				})
				continue
			}
			addCandidate(SessionSkill{
				Name:        name,
				Description: desc,
				Path:        entry.hit.Path,
				Scope:       "global",
				Origin:      "plugin",
				IsUser:      false,
				Tier:        3,
				Source:      "antigravity-plugin:" + entry.pluginName,
				Agents:      []string{"antigravity"},
			})
			continue
		}

		// Global, plugin-pack, or shared ~/.agents/skills entry
		managedOfficial := false
		managedPluginID := ""
		if entry.root.kind == "plugin-pack" {
			if raw := readMap[path.Join(path.Dir(entry.root.dir), officialManifestFile)]; len(raw) > 0 {
				var pack pluginPackManifest
				if json.Unmarshal(raw, &pack) == nil && pack.Owner == officialManifestOwner && pack.Version == astrorderPluginPackManifestVersion {
					if pid, ok := pack.Skills[name]; ok {
						if pid == "" {
							managedOfficial = true
						} else {
							managedPluginID = pid
						}
					}
				}
			}
		} else if raw := readMap[path.Join(entry.dir, officialManifestFile)]; len(raw) > 0 {
			var manifest officialManifest
			if json.Unmarshal(raw, &manifest) == nil && manifest.Owner == officialManifestOwner && manifest.Version == officialManifestVersion && manifest.Skill == name && manifest.Files["SKILL.md"] != "" {
				if _, official := officialskills.GetOfficialSkill(name); official && manifest.PluginID == "" {
					managedOfficial = true
				} else if strings.TrimSpace(manifest.PluginID) != "" {
					managedPluginID = strings.TrimSpace(manifest.PluginID)
				}
			}
		}

		nameKey := strings.ToLower(name)
		ps, isEnabledPluginSkill := pluginSkillMeta[nameKey]

		source := entry.root.agent + "-native"
		sourceURL := ""
		agentsList := []string{entry.root.agent}
		if entry.root.kind == "shared" {
			source = "skills.sh"
			agentsList = []string{"codex"}
			if lockEntry := asMap(lockedSkills[name]); lockEntry != nil {
				source = firstNonEmpty(asString(lockEntry["source"]), source)
				sourceURL = asString(lockEntry["sourceUrl"])
			}
		}

		origin := "user"
		isUser := true
		tier := 1
		displayName := ""
		pluginID := managedPluginID

		switch {
		case isSystemSkillPath(entry.hit.Path):
			origin, isUser, tier = "system", false, 4
		case managedPluginID != "" || isEnabledPluginSkill:
			origin, isUser, tier = "plugin", false, 3
			source = "astrorder-plugin-installed"
			if strings.TrimSpace(ps.DisplayName) != "" {
				displayName = strings.TrimSpace(ps.DisplayName)
			}
			if desc == "" && strings.TrimSpace(ps.Description) != "" {
				desc = strings.TrimSpace(ps.Description)
			}
			if pluginID == "" {
				pluginID = strings.TrimSpace(ps.PluginID)
			}
		case managedOfficial || isOfficialSkillName(name):
			origin, isUser, tier = "official", false, 3
			source = "astrorder-installed"
			displayName = officialSkillDisplayName(name)
		default:
			if asMap(lockedSkills[name]) != nil || source == "skills.sh" || sourceURL != "" {
				tier = 2
			}
		}

		addCandidate(SessionSkill{
			Name:        name,
			DisplayName: displayName,
			Description: desc,
			Path:        entry.hit.Path,
			Scope:       "global",
			Origin:      origin,
			IsUser:      isUser,
			Tier:        tier,
			Source:      source,
			PluginID:    pluginID,
			Agents:      agentsList,
		})
	}

	items := make([]SessionSkill, 0, len(byKey))
	for _, item := range byKey {
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Tier != items[j].Tier {
			return items[i].Tier < items[j].Tier
		}
		li := strings.ToLower(items[i].Name)
		lj := strings.ToLower(items[j].Name)
		if li != lj {
			return li < lj
		}
		return items[i].Name < items[j].Name
	})

	return &SessionSkillsResponse{
		TargetID:    env.Target().ID,
		AgentFamily: agentFamily,
		Workspace:   ws,
		Items:       items,
	}, nil
}
