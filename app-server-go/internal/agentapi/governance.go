package agentapi

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/store"
	"astrorder.dev/app-server/internal/targetfs"
)

const (
	pendingSharedProfileTTL = 30 * time.Minute
	maxSingleProfileBytes   = 256 * 1024
)

type pendingSharedProfile struct {
	bundleText string
	paths      []string
	expiresAt  time.Time
}

type projectGovernanceContext struct {
	ProjectKey   string
	ProjectID    string
	ProjectName  string
	SourceID     string
	ConnectionID string
	Workspace    string
	Tags         []string
}

type delegationGovernanceResult struct {
	Sensitivity           store.SensitivityEval
	AutoRoutedAgent       bool
	EffectivePrompt       string
	SharedProfilePaths    []string
	SharedProfileInjected bool
	SharedProfileWarnings []string
	ProjectContext        projectGovernanceContext
}

func isCodexAgentKind(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "codex", "codex-ssh":
		return true
	default:
		return false
	}
}

func parseStringListValue(raw any, fieldName string) ([]string, error) {
	if raw == nil {
		return []string{}, nil
	}
	switch v := raw.(type) {
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return []string{}, nil
		}
		var out []string
		for _, part := range strings.Split(trimmed, ",") {
			for _, line := range strings.Split(part, "\n") {
				if p := strings.TrimSpace(line); p != "" {
					out = append(out, p)
				}
			}
		}
		return out, nil
	case []string:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if p := strings.TrimSpace(item); p != "" {
				out = append(out, p)
			}
		}
		return out, nil
	case []any:
		out := make([]string, 0, len(v))
		for _, elem := range v {
			s, ok := elem.(string)
			if !ok {
				return nil, fmt.Errorf("%s must contain only strings", fieldName)
			}
			if p := strings.TrimSpace(s); p != "" {
				out = append(out, p)
			}
		}
		return out, nil
	default:
		return nil, fmt.Errorf("%s must be an array of strings or comma-separated string", fieldName)
	}
}

func (h *Handler) findRecommendedMaskedAgent(ctx context.Context, govCfg store.ProjectGovernanceConfig, preferredConnID, preferredSourceID string) (map[string]any, string) {
	agents, err := h.currentAgents(ctx)
	if err != nil || len(agents) == 0 {
		return nil, ""
	}
	wantScope := store.MachineScope(preferredConnID, preferredSourceID)

	type candidate struct {
		agent map[string]any
		id    string
		score int
	}
	var cands []candidate
	for _, a := range agents {
		kind, _ := a["kind"].(string)
		aid, _ := a["id"].(string)
		if strings.TrimSpace(aid) == "" || !govCfg.IsAgentMasked(aid, kind) {
			continue
		}
		aConn, _ := a["connection_id"].(string)
		aSource, _ := a["source_id"].(string)
		status, _ := a["status"].(string)
		score := 0
		if govCfg.AgentMasked[aid] {
			score += 20
		}
		if store.MachineScope(aConn, aSource) == wantScope {
			score += 100
		}
		switch strings.ToLower(strings.TrimSpace(status)) {
		case "ready", "connected", "online", "running", "idle":
			score += 50
		case "disconnected", "error", "offline":
			score -= 20
		}
		if strings.EqualFold(aid, "local-codex") || strings.EqualFold(aid, "codex") {
			score += 5
		}
		cands = append(cands, candidate{agent: a, id: aid, score: score})
	}
	if len(cands) == 0 {
		return nil, ""
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		return cands[i].id < cands[j].id
	})
	return cands[0].agent, cands[0].id
}

func isParentWorkspacePath(parentNorm, childNorm string) bool {
	if parentNorm == "" || childNorm == "" {
		return false
	}
	p := strings.ToLower(strings.TrimRight(strings.ReplaceAll(parentNorm, "\\", "/"), "/"))
	c := strings.ToLower(strings.TrimRight(strings.ReplaceAll(childNorm, "\\", "/"), "/"))
	if p == "" || c == "" {
		return false
	}
	if p == c {
		return true
	}
	return strings.HasPrefix(c, p+"/")
}

func (h *Handler) resolveProjectGovernanceContext(
	ctx context.Context,
	projectRef string,
	targetAgent map[string]any,
	workspace string,
) projectGovernanceContext {
	var connID, sourceID string
	if targetAgent != nil {
		connID, _ = targetAgent["connection_id"].(string)
		sourceID, _ = targetAgent["source_id"].(string)
		if sourceID == "" {
			sourceID, _ = targetAgent["id"].(string)
		}
	}
	res := projectGovernanceContext{
		SourceID:     sourceID,
		ConnectionID: connID,
		Workspace:    strings.TrimSpace(workspace),
	}
	if h.options.Store == nil {
		return res
	}

	projects, err := h.options.Store.ListProjects(ctx)
	if err != nil {
		return res
	}
	tagsMap, officeReg, _ := h.options.Store.ReadAllProjectTags(ctx)
	targetScope := store.MachineScope(connID, sourceID)
	hasAgentScope := targetAgent != nil

	var chosen map[string]any
	ref := strings.TrimSpace(projectRef)
	if ref != "" {
		wantPID := ref
		wantWS := normalizeProjectWorkspaceKey(ref)
		if strings.HasPrefix(ref, "project:") {
			if parts := strings.SplitN(strings.TrimPrefix(ref, "project:"), "\x00", 2); len(parts) == 2 {
				wantPID = parts[1]
			}
		} else if strings.HasPrefix(ref, "workspace:") {
			if parts := strings.SplitN(strings.TrimPrefix(ref, "workspace:"), "\x00", 2); len(parts) == 2 {
				wantWS = normalizeProjectWorkspaceKey(parts[1])
			}
		}
		var fallback map[string]any
		for _, p := range projects {
			pKey, _ := p["id"].(string)
			pID, _ := p["project_id"].(string)
			pName, _ := p["project_name"].(string)
			pWS, _ := p["workspace"].(string)
			pConn, _ := p["connection_id"].(string)
			pSource, _ := p["source_id"].(string)
			matches := pKey == ref ||
				(pID != "" && pID != "__no_project__" && pID == wantPID) ||
				strings.EqualFold(strings.TrimSpace(pName), ref) ||
				(wantWS != "" && normalizeProjectWorkspaceKey(pWS) == wantWS)
			if !matches {
				continue
			}
			if !hasAgentScope || store.MachineScope(pConn, pSource) == targetScope {
				chosen = p
				break
			}
			if fallback == nil {
				fallback = p
			}
		}
		if chosen == nil {
			chosen = fallback
		}
	}

	// Match by workspace (exact first, then longest parent directory prefix so subfolders inherit project tags/sensitivity)
	if chosen == nil && res.Workspace != "" {
		normTargetWS := store.NormalizeWorkspaceMatchKey(res.Workspace)
		bestPrefixLen := -1
		var fallbackPrefix map[string]any
		fallbackLen := -1
		for _, p := range projects {
			pWS, _ := p["workspace"].(string)
			normPWS := store.NormalizeWorkspaceMatchKey(pWS)
			if normPWS == "" {
				continue
			}
			if !isParentWorkspacePath(normPWS, normTargetWS) {
				continue
			}
			pConn, _ := p["connection_id"].(string)
			pSource, _ := p["source_id"].(string)
			sameScope := !hasAgentScope || store.MachineScope(pConn, pSource) == targetScope
			if sameScope {
				if len(normPWS) > bestPrefixLen {
					bestPrefixLen = len(normPWS)
					chosen = p
				}
			} else if len(normPWS) > fallbackLen {
				fallbackLen = len(normPWS)
				fallbackPrefix = p
			}
		}
		if chosen == nil {
			chosen = fallbackPrefix
		}
	}

	if chosen != nil {
		res.ProjectKey, _ = chosen["id"].(string)
		res.ProjectID, _ = chosen["project_id"].(string)
		res.ProjectName, _ = chosen["project_name"].(string)
		if pSource, _ := chosen["source_id"].(string); pSource != "" {
			res.SourceID = pSource
		}
		if pConn, _ := chosen["connection_id"].(string); pConn != "" {
			res.ConnectionID = pConn
		}
		if res.Workspace == "" {
			res.Workspace, _ = chosen["workspace"].(string)
		}
		pWS, _ := chosen["workspace"].(string)
		tags, _ := store.ResolveProjectTags(tagsMap, officeReg, res.ProjectKey, res.ProjectID, res.SourceID, res.ConnectionID, pWS)
		res.Tags = tags
		return res
	}

	tags, _ := store.ResolveProjectTags(tagsMap, officeReg, "", "", res.SourceID, res.ConnectionID, res.Workspace)
	res.Tags = tags
	return res
}

func isPosixPathOnWindows(p string) bool {
	return runtime.GOOS == "windows" && strings.HasPrefix(strings.TrimSpace(p), "/")
}

func posixDirOf(p string) string {
	clean := strings.TrimSpace(p)
	if !strings.HasPrefix(clean, "/") {
		return filepath.Dir(clean)
	}
	dir := path.Dir(clean)
	if dir == "" || dir == "." {
		return "/"
	}
	return dir
}

func (h *Handler) readProfileFile(ctx context.Context, rawPath, preferredConnID string) (string, error) {
	cleanPath := strings.TrimSpace(rawPath)
	if cleanPath == "" {
		return "", fmt.Errorf("empty profile path")
	}

	// 1. Native local read when path belongs to current host OS
	if !isPosixPathOnWindows(cleanPath) && filepath.IsAbs(cleanPath) {
		if info, err := os.Stat(cleanPath); err == nil && !info.IsDir() {
			data, rErr := os.ReadFile(cleanPath)
			if rErr == nil {
				if len(data) > maxSingleProfileBytes {
					data = data[:maxSingleProfileBytes]
				}
				return string(data), nil
			}
		}
	}

	// 2. Fallback / cross-host read via FileResolver (supports local, WSL, and SSH)
	if h.options.FileResolver == nil {
		// Try direct os.ReadFile one last time for relative paths in tests
		if data, err := os.ReadFile(cleanPath); err == nil {
			if len(data) > maxSingleProfileBytes {
				data = data[:maxSingleProfileBytes]
			}
			return string(data), nil
		}
		return "", fmt.Errorf("file not found locally and remote file resolver is unavailable: %s", cleanPath)
	}

	candidateConns := make([]string, 0, 4)
	seenConn := map[string]bool{}
	addConn := func(cid string) {
		cid = strings.TrimSpace(cid)
		if cid == "" || cid == targetfs.LocalConnectionID || seenConn[cid] {
			return
		}
		seenConn[cid] = true
		candidateConns = append(candidateConns, cid)
	}

	if preferredConnID != "" && preferredConnID != targetfs.LocalConnectionID {
		addConn(preferredConnID)
	}
	if h.options.Store != nil {
		if conns, err := h.options.Store.ListSSHConnections(ctx); err == nil {
			// Prefer ready/connected connections first
			for _, c := range conns {
				st, _ := c["state"].(string)
				id, _ := c["id"].(string)
				if strings.EqualFold(st, "ready") || strings.EqualFold(st, "connected") {
					addConn(id)
				}
			}
			for _, c := range conns {
				id, _ := c["id"].(string)
				addConn(id)
			}
		}
	}

	dir := posixDirOf(cleanPath)
	var lastErr error
	for _, cid := range candidateConns {
		readCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		resolved, err := h.options.FileResolver.Resolve(readCtx, targetfs.ResolveRequest{
			Workspace:    dir,
			ConnectionID: cid,
			ExtraRoots:   []string{dir},
		})
		if err != nil {
			cancel()
			lastErr = err
			continue
		}
		res, err := resolved.FileSystem.Read(readCtx, cleanPath)
		if err != nil {
			cancel()
			lastErr = err
			continue
		}
		data, rErr := io.ReadAll(io.LimitReader(res.Reader, maxSingleProfileBytes))
		_ = res.Reader.Close()
		cancel()
		if rErr != nil {
			lastErr = rErr
			continue
		}
		return string(data), nil
	}

	if lastErr != nil {
		return "", fmt.Errorf("failed to read shared profile %s: %w", cleanPath, lastErr)
	}
	return "", fmt.Errorf("shared profile file not found: %s", cleanPath)
}

func (h *Handler) loadSharedProfileBundle(ctx context.Context, paths []string, preferredConnID string, maxChars int) (string, []string, []string) {
	if len(paths) == 0 {
		return "", nil, nil
	}
	if maxChars <= 0 {
		maxChars = store.DefaultSharedProfileMaxChars
	}
	var sections []string
	var loaded []string
	var warnings []string

	for _, p := range paths {
		content, err := h.readProfileFile(ctx, p, preferredConnID)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", p, err))
			continue
		}
		trimmed := strings.TrimSpace(content)
		if trimmed == "" {
			continue
		}
		loaded = append(loaded, p)
		sections = append(sections, fmt.Sprintf("--- 来源: %s ---\n%s", p, trimmed))
	}
	if len(sections) == 0 {
		return "", nil, warnings
	}

	body := strings.Join(sections, "\n\n")
	runes := []rune(body)
	if len(runes) > maxChars {
		body = strings.TrimSpace(string(runes[:maxChars])) + "\n...(共享偏好包已按长度上限截断)"
	}
	bundle := "【工作偏好与决策尺度参考】\n以下内容来自项目/标签组绑定的共享工作偏好包（跨 Agent 统一判断尺度），请在本轮分析与执行中优先遵循：\n\n" + body + "\n【工作偏好参考结束】"
	return bundle, loaded, warnings
}

func (h *Handler) storePendingSharedProfile(sessionKey, bundle string, paths []string) {
	if sessionKey == "" || strings.TrimSpace(bundle) == "" {
		return
	}
	h.pendingProfilesMu.Lock()
	defer h.pendingProfilesMu.Unlock()
	if h.pendingProfiles == nil {
		h.pendingProfiles = map[string]pendingSharedProfile{}
	}
	now := time.Now()
	for k, v := range h.pendingProfiles {
		if now.After(v.expiresAt) {
			delete(h.pendingProfiles, k)
		}
	}
	h.pendingProfiles[sessionKey] = pendingSharedProfile{
		bundleText: bundle,
		paths:      append([]string(nil), paths...),
		expiresAt:  now.Add(pendingSharedProfileTTL),
	}
}

func (h *Handler) consumePendingSharedProfile(sessionKey string) (string, []string) {
	if sessionKey == "" {
		return "", nil
	}
	h.pendingProfilesMu.Lock()
	defer h.pendingProfilesMu.Unlock()
	if h.pendingProfiles == nil {
		return "", nil
	}
	entry, ok := h.pendingProfiles[sessionKey]
	if !ok {
		return "", nil
	}
	delete(h.pendingProfiles, sessionKey)
	if time.Now().After(entry.expiresAt) {
		return "", nil
	}
	return entry.bundleText, entry.paths
}

func (h *Handler) evaluateDelegationGovernance(
	ctx context.Context,
	projectRef string,
	targetAgent map[string]any,
	targetModel string,
	callerAgentID string,
	callerConnID string,
	workspace string,
	prompt string,
	attachPaths []string,
	allowNonMasked bool,
	noSharedProfile bool,
) (delegationGovernanceResult, map[string]any, string, error) {
	govCfg, err := h.options.Store.ReadProjectGovernance(ctx)
	if err != nil {
		govCfg = store.DefaultProjectGovernanceConfig()
	}

	projCtx := h.resolveProjectGovernanceContext(ctx, projectRef, targetAgent, workspace)
	evalWS := workspace
	if evalWS == "" {
		evalWS = projCtx.Workspace
	}
	eval := store.EvaluateSensitivity(govCfg, projCtx.ProjectKey, projCtx.SourceID, projCtx.ConnectionID, evalWS, prompt, attachPaths)

	out := delegationGovernanceResult{
		Sensitivity:    eval,
		EffectivePrompt: prompt,
		ProjectContext: projCtx,
	}

	chosenAgent := targetAgent
	chosenAgentID := ""
	if chosenAgent != nil {
		chosenAgentID, _ = chosenAgent["id"].(string)
	}

	prefConn := projCtx.ConnectionID
	prefSource := projCtx.SourceID
	if prefConn == "" && callerConnID != "" {
		prefConn = callerConnID
	}
	if prefSource == "" && callerAgentID != "" {
		prefSource = callerAgentID
	}

	// P1-5: High-sensitivity routing / blocking guardrail (recognizes both masked agents & self-hosted models)
	if eval.Hit {
		recAgent, recID := h.findRecommendedMaskedAgent(ctx, govCfg, prefConn, prefSource)
		if chosenAgent == nil {
			if recAgent == nil || recID == "" {
				return out, nil, "", NewAgentApiError(
					"sensitivity_blocked",
					fmt.Sprintf("命中高敏规则 [%s]，需自动路由至走脱敏网关的 Agent，但当前未找到可用的脱敏通道 Agent。", strings.Join(eval.MatchedRules, ", ")),
				)
			}
			chosenAgent = recAgent
			chosenAgentID = recID
			out.AutoRoutedAgent = true
		} else {
			targetKind, _ := chosenAgent["kind"].(string)
			trust := govCfg.ChannelTrust(chosenAgentID, targetKind, targetModel)
			if trust == "external" && !allowNonMasked {
				suggestion := "请先配置走脱敏网关的 Agent 或自建模型"
				if recID != "" {
					suggestion = fmt.Sprintf("建议改派脱敏网关 Agent '%s'（或指定已标记的自建模型 / 省略 --agent-id 自动路由）", recID)
				}
				return out, nil, "", NewAgentApiError(
					"sensitivity_blocked",
					fmt.Sprintf("高敏脱敏网关护栏已阻断：命中规则 [%s]，目标 Agent '%s' (%s) 未标记脱敏网关且未使用自建模型。%s；如确需放行，请显式传入 --allow-non-masked。", strings.Join(eval.MatchedRules, ", "), chosenAgentID, targetKind, suggestion),
				)
			}
		}
	}

	// P1-4: Explicit shared work preference packs (ordinary projects never get unsolicited Noosphere text injected)
	if !noSharedProfile {
		profilePaths := store.ResolveSharedProfilePaths(govCfg, projCtx.ProjectKey, projCtx.SourceID, projCtx.ConnectionID, evalWS, projCtx.Tags)
		if len(profilePaths) > 0 {
			readConn := prefConn
			if readConn == "" && chosenAgent != nil {
				readConn, _ = chosenAgent["connection_id"].(string)
			}
			bundle, loaded, warnings := h.loadSharedProfileBundle(ctx, profilePaths, readConn, govCfg.SharedProfileMaxChars)
			out.SharedProfileWarnings = warnings
			if bundle != "" && len(loaded) > 0 {
				out.SharedProfilePaths = append(out.SharedProfilePaths, loaded...)
				out.SharedProfileInjected = true
				if strings.TrimSpace(prompt) != "" {
					out.EffectivePrompt = bundle + "\n\n" + prompt
				} else {
					out.EffectivePrompt = bundle
				}
			}
		}
	}

	return out, chosenAgent, chosenAgentID, nil
}

func (h *Handler) invokeGovernanceGet(ctx context.Context, payload map[string]any) (any, error) {
	cfg, err := h.options.Store.ReadProjectGovernance(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":                       true,
		"sensitivity_rules":        cfg.SensitivityRules,
		"project_sensitivity":      cfg.ProjectSensitivity,
		"project_shared_profiles":  cfg.ProjectSharedProfiles,
		"tag_shared_profiles":      cfg.TagSharedProfiles,
		"shared_profile_max_chars": cfg.SharedProfileMaxChars,
		"agent_masked":             cfg.AgentMasked,
		"self_hosted_models":       cfg.SelfHostedModels,
	}, nil
}

func (h *Handler) invokeGovernanceUpdate(ctx context.Context, payload map[string]any) (any, error) {
	principal, hasPrincipal := principalFromContext(ctx)
	if !hasPrincipal || principal != auth.PrincipalBrowser {
		return nil, NewAgentApiError("forbidden", "governance.update 仅限管理员浏览器授权通道修改，禁止 Agent 直接修改或删除全局脱敏规则与可信通道配置")
	}
	if callerClaimsFromContext(ctx) != nil {
		return nil, NewAgentApiError("forbidden", "governance.update 禁止通过 Agent 会话令牌调用")
	}
	if _, hasCaller := payload["caller"]; hasCaller || hasRawCallerFields(payload) {
		return nil, NewAgentApiError("forbidden", "governance.update 禁止由 Agent 会话调用")
	}

	cfg, err := h.options.Store.ReadProjectGovernance(ctx)
	if err != nil {
		return nil, err
	}

	changed := false
	if rawRules, exists := payload["sensitivity_rules"]; exists {
		rules, err := parseStringListValue(rawRules, "sensitivity_rules")
		if err != nil {
			return nil, NewAgentApiError("invalid_input", err.Error())
		}
		cfg.SensitivityRules = store.NormalizeSensitivityRules(rules)
		changed = true
	}
	if rawAdd, exists := payload["add_sensitivity_rules"]; exists && rawAdd != nil {
		rules, err := parseStringListValue(rawAdd, "add_sensitivity_rules")
		if err != nil {
			return nil, NewAgentApiError("invalid_input", err.Error())
		}
		cfg.SensitivityRules = store.NormalizeSensitivityRules(append(cfg.SensitivityRules, rules...))
		changed = true
	}
	if rawRemove, exists := payload["remove_sensitivity_rules"]; exists && rawRemove != nil {
		dropList, err := parseStringListValue(rawRemove, "remove_sensitivity_rules")
		if err != nil {
			return nil, NewAgentApiError("invalid_input", err.Error())
		}
		drop := map[string]bool{}
		for _, r := range dropList {
			drop[strings.ToLower(strings.TrimSpace(r))] = true
		}
		kept := make([]string, 0, len(cfg.SensitivityRules))
		for _, r := range cfg.SensitivityRules {
			if !drop[strings.ToLower(strings.TrimSpace(r))] {
				kept = append(kept, r)
			}
		}
		cfg.SensitivityRules = kept
		changed = true
	}

	// Convenience single-tag binding: {"tag": "公司", "shared_profile_paths": ["..."]}
	if tagRaw := strings.TrimSpace(payloadString(payload, "tag")); tagRaw != "" {
		normTag := store.NormalizeProjectTag(tagRaw)
		if normTag == "" {
			return nil, NewAgentApiError("invalid_input", "tag cannot be empty")
		}
		rawPaths, hasPaths := payload["shared_profile_paths"]
		if !hasPaths {
			rawPaths, hasPaths = payload["profile_paths"]
		}
		if !hasPaths {
			return nil, NewAgentApiError("invalid_input", "shared_profile_paths is required when tag is provided")
		}
		paths, err := parseStringListValue(rawPaths, "shared_profile_paths")
		if err != nil {
			return nil, NewAgentApiError("invalid_input", err.Error())
		}
		if cfg.TagSharedProfiles == nil {
			cfg.TagSharedProfiles = map[string][]string{}
		}
		if len(paths) == 0 {
			delete(cfg.TagSharedProfiles, normTag)
		} else {
			cfg.TagSharedProfiles[normTag] = store.NormalizeGovernancePaths(paths)
		}
		changed = true
	}

	if rawTagMap, exists := payload["tag_shared_profiles"]; exists && rawTagMap != nil {
		m, ok := rawTagMap.(map[string]any)
		if !ok {
			return nil, NewAgentApiError("invalid_input", "tag_shared_profiles must be an object mapping tag to path list")
		}
		next := make(map[string][]string, len(m))
		for k, v := range m {
			paths, err := parseStringListValue(v, "tag_shared_profiles."+k)
			if err != nil {
				return nil, NewAgentApiError("invalid_input", err.Error())
			}
			if normTag := store.NormalizeProjectTag(k); normTag != "" && len(paths) > 0 {
				next[normTag] = store.NormalizeGovernancePaths(paths)
			}
		}
		cfg.TagSharedProfiles = next
		changed = true
	}

	if rawMax, exists := payload["shared_profile_max_chars"]; exists && rawMax != nil {
		n, ok := parseLooseInt(rawMax)
		if !ok || n < store.MinSharedProfileMaxChars || n > store.MaxSharedProfileMaxChars {
			return nil, NewAgentApiError("invalid_input", fmt.Sprintf("shared_profile_max_chars must be between %d and %d", store.MinSharedProfileMaxChars, store.MaxSharedProfileMaxChars))
		}
		cfg.SharedProfileMaxChars = n
		changed = true
	}

	if rawMasked, exists := payload["agent_masked"]; exists && rawMasked != nil {
		m, ok := rawMasked.(map[string]any)
		if !ok {
			return nil, NewAgentApiError("invalid_input", "agent_masked must be an object mapping agent_id to boolean")
		}
		next := make(map[string]bool, len(m))
		for k, v := range m {
			b, ok := parseLooseBool(v)
			if !ok {
				return nil, NewAgentApiError("invalid_input", "agent_masked values must be booleans")
			}
			if ck := strings.TrimSpace(k); ck != "" {
				next[ck] = b
			}
		}
		cfg.AgentMasked = next
		changed = true
	}

	if rawSelfModels, exists := payload["self_hosted_models"]; exists {
		models, err := parseStringListValue(rawSelfModels, "self_hosted_models")
		if err != nil {
			return nil, NewAgentApiError("invalid_input", err.Error())
		}
		cfg.SelfHostedModels = store.NormalizeSensitivityRules(models)
		changed = true
	}

	if !changed {
		return nil, NewAgentApiError("invalid_input", "at least one governance field is required")
	}

	saved, err := h.options.Store.SaveProjectGovernance(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":                       true,
		"sensitivity_rules":        saved.SensitivityRules,
		"project_sensitivity":      saved.ProjectSensitivity,
		"project_shared_profiles":  saved.ProjectSharedProfiles,
		"tag_shared_profiles":      saved.TagSharedProfiles,
		"shared_profile_max_chars": saved.SharedProfileMaxChars,
		"agent_masked":             saved.AgentMasked,
		"self_hosted_models":       saved.SelfHostedModels,
	}, nil
}
