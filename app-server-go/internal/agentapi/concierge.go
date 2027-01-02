package agentapi

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"astrorder.dev/app-server/internal/noosphere"
)

// ConciergeDelegateRequest carries a background task delegated from the Noosphere Concierge control plane.
type ConciergeDelegateRequest struct {
	OperationID  string
	AgentID      string
	Project      string
	Workspace    string
	Title        string
	Prompt       string
	RealmID      string
	ApprovalMode string
}

// ConciergeDelegateResult reports the spawned child session and active completion watch.
type ConciergeDelegateResult struct {
	AgentID         string
	SessionID       string
	SessionKey      string
	WatchID         string
	ProjectName     string
	Workspace       string
	AutoRoutedCodex bool
	SensitivityHit  bool
}

// StewardTurnRequest sends a voice/text turn to the user's bound persistent Steward session
// (creating a new session only on first turn, after rotation, or if the prior session was deleted).
type StewardTurnRequest struct {
	OperationID        string
	ExistingSessionKey string
	ForceNewSession    bool
	ProjectKey         string
	ProjectName        string
	Workspace          string
	AgentID            string
	Model              string
	Provider           string
	Effort             string
	Prompt             string
	RealmID            string
	VoiceMode          bool
	ApprovalMode       string
}

const voiceDialoguePromptPrefix = "[语音对话模式：用户当前正在与你进行语音交互，你的回复将直接通过语音朗读给用户听。请用自然口语直接回答核心结论与最多 2～3 个简明要点，控制在 180 字以内；禁止使用 Markdown 符号（如 **、#、代码块）、长编号清单或“直接选编号”等纯文字排版引导语。如需控制电脑或打开视频/音乐/网页供用户观看，可自主调用 `aoa desktop avatar-display --mode mini|hidden|fullscreen` 调整桌面全息化身形态（fullscreen 全屏、mini 角落迷你球、hidden 完全隐藏但保持语音收音与播报待命）；例如打开视频或看网页时主动切到 hidden 或 mini，避免执行完毕后遮挡画面。]\n\n"

// StewardTurnResult reports which persistent Steward session received the turn and its reply watcher.
type StewardTurnResult struct {
	AgentID      string
	SessionID    string
	SessionKey   string
	SessionTitle string
	WatchID      string
	CreatedNew   bool
	Workspace    string
	ProjectName  string
}

// SetOnConciergeWatchCompleted connects SessionWatchManager completions for "concierge"
// parent keys back to internal/concierge.Service.OnWatchCompleted.
func (h *Handler) SetOnConciergeWatchCompleted(fn func(ctx context.Context, rec SessionWatch)) {
	if h == nil || h.sessionWatcher == nil {
		return
	}
	h.sessionWatcher.SetOnCompleted(fn)
}

// SetOnSelfWatchCompleted connects SessionWatchManager completions whose parent
// session is a private Noosphere digital twin session (native_kind='noosphere_self').
func (h *Handler) SetOnSelfWatchCompleted(fn func(ctx context.Context, rec SessionWatch)) {
	if h == nil || h.sessionWatcher == nil {
		return
	}
	h.sessionWatcher.SetOnSelfCompleted(fn)
}

// SetOnConciergeWatchProgress connects SessionWatchManager live activity signals
// back to internal/concierge.Service.OnWatchProgress for voice-mode progress narration.
func (h *Handler) SetOnConciergeWatchProgress(fn func(ctx context.Context, act SessionWatchActivity)) {
	if h == nil || h.sessionWatcher == nil {
		return
	}
	h.sessionWatcher.SetOnProgress(fn)
}

// WatchSessionForConcierge attaches a completion watcher owned by the Concierge control plane.
func (h *Handler) WatchSessionForConcierge(ctx context.Context, agentID, sessionID, title string) (string, error) {
	if h == nil || h.sessionWatcher == nil {
		return "", nil
	}
	watch, _, err := h.sessionWatcher.Start(ctx, sessionWatchStartOpts{
		ParentKey:           "concierge",
		ChildAgentID:        strings.TrimSpace(agentID),
		ChildSessionID:      strings.TrimSpace(sessionID),
		ChildTitle:          strings.TrimSpace(title),
		WaitForNewReplyOnly: true,
	})
	if err != nil {
		return "", err
	}
	return watch.ID, nil
}

// DelegateForConcierge spawns an isolated background session through Astrorder's full
// governance stack (sensitivity detection, Codex masked auto-routing, Realm Mind Capsule
// injection) and starts a concierge-owned completion watch.
func (h *Handler) DelegateForConcierge(ctx context.Context, req ConciergeDelegateRequest) (ConciergeDelegateResult, error) {
	if h == nil || h.options.Store == nil {
		return ConciergeDelegateResult{}, NewAgentApiError("unavailable", "store is not configured")
	}
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return ConciergeDelegateResult{}, NewAgentApiError("invalid_input", "prompt is required")
	}

	var targetAgent map[string]any
	agentID := strings.TrimSpace(req.AgentID)
	if agentID != "" {
		a, err := h.options.Store.GetAgent(ctx, agentID)
		if err != nil {
			return ConciergeDelegateResult{}, err
		}
		targetAgent = a
	}

	// Run full governance evaluation (high sensitivity -> masked gateway / self-hosted model + Mind Capsule).
	govRes, routedAgent, routedAgentID, govErr := h.evaluateDelegationGovernance(
		ctx,
		req.Project,
		targetAgent,
		"",
		"",
		"",
		req.Workspace,
		prompt,
		nil,
		false,
		false,
	)
	if govErr != nil {
		return ConciergeDelegateResult{}, govErr
	}
	if targetAgent == nil {
		if routedAgent != nil && routedAgentID != "" {
			targetAgent = routedAgent
			agentID = routedAgentID
		} else {
			preferredConnID := h.inferProjectConnectionID(ctx, "", req.Project, req.Workspace)
			picked, pickedID := h.pickDefaultConciergeAgent(ctx, preferredConnID)
			if picked == nil || pickedID == "" {
				return ConciergeDelegateResult{}, NewAgentApiError("unavailable", "当前没有可用的执行 Agent")
			}
			targetAgent = picked
			agentID = pickedID
		}
	}

	_, resolvedProjName, workspace, _ := h.resolveSessionProject(ctx, req.Project, targetAgent, req.Workspace)
	if workspace == "" {
		workspace = h.options.DefaultWorkspace
	}

	effectivePrompt := strings.TrimSpace(govRes.EffectivePrompt)
	if effectivePrompt == "" {
		effectivePrompt = prompt
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "[识海化身] 后台任务"
	}
	approvalMode := strings.TrimSpace(req.ApprovalMode)
	if approvalMode == "" {
		approvalMode = "full_access"
	}

	spawnRes, err := h.SpawnForBot(ctx, map[string]any{
		"operation_id":  req.OperationID,
		"agent_id":      agentID,
		"title":         title,
		"workspace":     workspace,
		"prompt":        effectivePrompt,
		"approval_mode": approvalMode,
	})
	if err != nil {
		return ConciergeDelegateResult{}, err
	}

	sessMap, _ := spawnRes["session"].(map[string]any)
	sid, _ := sessMap["session_id"].(string)
	if sid == "" {
		sid, _ = sessMap["id"].(string)
	}
	aid, _ := sessMap["agent_id"].(string)
	if aid == "" {
		aid = agentID
	}
	if sid == "" {
		return ConciergeDelegateResult{}, fmt.Errorf("spawned session missing session_id")
	}

	watchID, _ := h.WatchSessionForConcierge(ctx, aid, sid, title)

	return ConciergeDelegateResult{
		AgentID:         aid,
		SessionID:       sid,
		SessionKey:      aid + "::" + sid,
		WatchID:         watchID,
		ProjectName:     resolvedProjName,
		Workspace:       workspace,
		AutoRoutedCodex: govRes.AutoRoutedAgent,
		SensitivityHit:  govRes.Sensitivity.Hit,
	}, nil
}

// SendToStewardSession routes an utterance into the user's persistent bound project/Agent
// Steward session (continuing the previous session unless ForceNewSession is true or the
// prior session no longer exists), and registers a completion watcher for the turn reply.
func (h *Handler) SendToStewardSession(ctx context.Context, req StewardTurnRequest) (StewardTurnResult, error) {
	if h == nil || h.options.Store == nil {
		return StewardTurnResult{}, NewAgentApiError("unavailable", "store is not configured")
	}
	rawPrompt := strings.TrimSpace(req.Prompt)
	if rawPrompt == "" {
		return StewardTurnResult{}, NewAgentApiError("invalid_input", "prompt is required")
	}
	outboundPrompt := rawPrompt
	if req.VoiceMode {
		outboundPrompt = voiceDialoguePromptPrefix + rawPrompt
	}

	// Path A: Continue the existing sticky Steward session when valid and matching bound agent.
	if !req.ForceNewSession && strings.Contains(strings.TrimSpace(req.ExistingSessionKey), "::") {
		parts := strings.SplitN(strings.TrimSpace(req.ExistingSessionKey), "::", 2)
		aid, sid := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
		if aid != "" && sid != "" && (strings.TrimSpace(req.AgentID) == "" || strings.EqualFold(aid, strings.TrimSpace(req.AgentID))) {
			if existing, err := h.options.Store.GetSession(ctx, aid, sid); err == nil && existing != nil {
				// If this Realm now points to a dedicated managed Noosphere workspace and the prior
				// sticky session lived in an older/different workspace, rotate cleanly to Path B.
				existingWS, _ := existing["workspace"].(string)
				workspaceMismatch := noosphere.IsManagedNoosphereWorkspace(req.Workspace) &&
					!strings.EqualFold(
						strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(existingWS), "\\", "/"), "/"),
						strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(req.Workspace), "\\", "/"), "/"),
					)
				if !workspaceMismatch {
					var base childReplySnapshot
					if h.sessionWatcher != nil {
						_, _ = h.sessionWatcher.Cancel("concierge_steward", "", aid+"::"+sid)
						base = h.sessionWatcher.inspectChildMessages(ctx, aid, sid)
					}
					if sendErr := h.Send(ctx, aid+"::"+sid, outboundPrompt); sendErr == nil {
						title, _ := existing["title"].(string)
						ws, _ := existing["workspace"].(string)
						watchID := ""
						if h.sessionWatcher != nil {
							if w, _, wErr := h.sessionWatcher.Start(ctx, sessionWatchStartOpts{
								ParentKey:              "concierge_steward",
								ChildAgentID:           aid,
								ChildSessionID:         sid,
								ChildTitle:             title,
								TurnID:                 req.OperationID,
								EmitProgress:           req.VoiceMode,
								WaitForNewReplyOnly:    true,
								BaselineAssistantCount: base.assistantCount,
								BaselineAssistantID:    base.latestAssistantID,
							}); wErr == nil {
								watchID = w.ID
							}
						}
						return StewardTurnResult{
							AgentID:      aid,
							SessionID:    sid,
							SessionKey:   aid + "::" + sid,
							SessionTitle: title,
							WatchID:      watchID,
							CreatedNew:   false,
							Workspace:    ws,
							ProjectName:  req.ProjectName,
						}, nil
					}
				}
			}
		}
	}

	// Path B: Create a fresh persistent Steward session bound to the configured project/workspace & agent.
	var targetAgent map[string]any
	agentID := strings.TrimSpace(req.AgentID)
	if agentID != "" {
		a, err := h.options.Store.GetAgent(ctx, agentID)
		if err != nil {
			return StewardTurnResult{}, err
		}
		targetAgent = a
	}
	if targetAgent == nil {
		preferredConnID := h.inferProjectConnectionID(ctx, req.ProjectKey, req.ProjectName, req.Workspace)
		picked, pickedID := h.pickDefaultConciergeAgent(ctx, preferredConnID)
		if picked == nil || pickedID == "" {
			return StewardTurnResult{}, NewAgentApiError("unavailable", "当前没有可用的执行 Agent")
		}
		targetAgent = picked
		agentID = pickedID
	}

	projectRef := strings.TrimSpace(req.ProjectName)
	if projectRef == "" {
		projectRef = strings.TrimSpace(req.ProjectKey)
	}
	var resolvedProjName, workspace string
	if noosphere.IsManagedNoosphereWorkspace(req.Workspace) {
		workspace = strings.TrimSpace(req.Workspace)
		resolvedProjName = strings.TrimSpace(req.ProjectName)
	} else {
		_, resolvedProjName, workspace, _ = h.resolveSessionProject(ctx, projectRef, targetAgent, req.Workspace)
		if workspace == "" {
			workspace = strings.TrimSpace(req.Workspace)
		}
	}
	if workspace == "" {
		workspace = h.options.DefaultWorkspace
	}
	projLabel := resolvedProjName
	if projLabel == "" {
		projLabel = projectRef
	}
	if projLabel == "" {
		projLabel = "常驻总控"
	}

	// Driven by <bound_workspace>/AGENTS.md plus a one-time Noosphere Realm bootstrap
	// injected on turn 1 of every newly created Steward session (never repeated on turn 2+);
	// voice turns prepend a concise spoken-style hint while keeping text turns verbatim.
	realmForBootstrap := strings.TrimSpace(req.RealmID)
	if realmForBootstrap == "" {
		realmForBootstrap = "auto"
	}
	approvalMode := strings.ToLower(strings.TrimSpace(req.ApprovalMode))
	switch approvalMode {
	case "full_access", "auto", "manual":
	default:
		approvalMode = "auto"
	}
	spawnPayload := map[string]any{
		"operation_id":       req.OperationID,
		"agent_id":           agentID,
		"title":              "New Session",
		"workspace":          workspace,
		"prompt":             outboundPrompt,
		"approval_mode":      approvalMode,
		"noosphere_realm_id": realmForBootstrap,
	}
	if m := strings.TrimSpace(req.Model); m != "" {
		spawnPayload["model"] = m
	}
	if p := strings.TrimSpace(req.Provider); p != "" {
		spawnPayload["provider"] = p
	}
	if e := strings.TrimSpace(req.Effort); e != "" {
		spawnPayload["effort"] = e
	}

	spawnRes, err := h.SpawnForBot(ctx, spawnPayload)
	if err != nil {
		return StewardTurnResult{}, err
	}
	sessMap, _ := spawnRes["session"].(map[string]any)
	sid, _ := sessMap["session_id"].(string)
	if sid == "" {
		sid, _ = sessMap["id"].(string)
	}
	aid, _ := sessMap["agent_id"].(string)
	if aid == "" {
		aid = agentID
	}
	if sid == "" {
		return StewardTurnResult{}, fmt.Errorf("spawned steward session missing session_id")
	}

	// Read back the real auto-generated session title (falling back to a concise snippet of the prompt).
	title := ""
	if h.options.Store != nil {
		if latest, sErr := h.options.Store.GetSession(ctx, aid, sid); sErr == nil && latest != nil {
			if t, _ := latest["title"].(string); strings.TrimSpace(t) != "" && !strings.EqualFold(strings.TrimSpace(t), "new session") {
				title = strings.TrimSpace(t)
			}
		}
	}
	if title == "" {
		runes := []rune(strings.TrimSpace(rawPrompt))
		if len(runes) > 20 {
			title = string(runes[:20])
		} else {
			title = string(runes)
		}
	}

	watchID := ""
	if h.sessionWatcher != nil {
		if w, _, wErr := h.sessionWatcher.Start(ctx, sessionWatchStartOpts{
			ParentKey:           "concierge_steward",
			ChildAgentID:        aid,
			ChildSessionID:      sid,
			ChildTitle:          title,
			TurnID:              req.OperationID,
			EmitProgress:        req.VoiceMode,
			WaitForNewReplyOnly: true,
		}); wErr == nil {
			watchID = w.ID
		}
	}

	return StewardTurnResult{
		AgentID:      aid,
		SessionID:    sid,
		SessionKey:   aid + "::" + sid,
		SessionTitle: title,
		WatchID:      watchID,
		CreatedNew:   true,
		Workspace:    workspace,
		ProjectName:  projLabel,
	}, nil
}

func (h *Handler) inferProjectConnectionID(ctx context.Context, projectKey, projectName, workspace string) string {
	if h == nil || h.options.Store == nil {
		return ""
	}
	projects, err := h.options.Store.ListProjects(ctx)
	if err != nil {
		return ""
	}
	wantKey := strings.TrimSpace(projectKey)
	wantName := strings.TrimSpace(projectName)
	wantWS := strings.ToLower(strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(workspace), "\\", "/"), "/"))
	for _, p := range projects {
		pKey, _ := p["id"].(string)
		if pKey == "" {
			pKey, _ = p["key"].(string)
		}
		pID, _ := p["project_id"].(string)
		pName, _ := p["project_name"].(string)
		if pName == "" {
			pName, _ = p["name"].(string)
		}
		pWS, _ := p["workspace"].(string)
		normWS := strings.ToLower(strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(pWS), "\\", "/"), "/"))
		matched := (wantKey != "" && (pKey == wantKey || pID == wantKey)) ||
			(wantWS != "" && normWS != "" && normWS == wantWS) ||
			(wantName != "" && strings.EqualFold(pName, wantName))
		if matched {
			connID, _ := p["connection_id"].(string)
			return strings.TrimSpace(connID)
		}
	}
	return ""
}

func (h *Handler) pickDefaultConciergeAgent(ctx context.Context, preferredConnID string) (map[string]any, string) {
	agents, err := h.currentAgents(ctx)
	if err != nil || len(agents) == 0 {
		return nil, ""
	}
	wantConn := strings.TrimSpace(preferredConnID)
	type cand struct {
		agent map[string]any
		id    string
		score int
	}
	var cands []cand
	for _, a := range agents {
		id, _ := a["id"].(string)
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		status, _ := a["status"].(string)
		kind, _ := a["kind"].(string)
		connID, _ := a["connection_id"].(string)
		connID = strings.TrimSpace(connID)
		sc := 0
		switch strings.ToLower(strings.TrimSpace(status)) {
		case "ready", "connected", "online", "running", "idle":
			sc += 100
		case "disconnected", "error", "offline":
			sc -= 50
		}
		if wantConn != "" {
			if strings.EqualFold(connID, wantConn) {
				sc += 200
			}
		} else if connID == "" || strings.EqualFold(connID, "local") {
			sc += 30
		}
		switch strings.ToLower(strings.TrimSpace(kind)) {
		case "codex", "codex-ssh":
			sc += 25
		case "antigravity", "antigravity-ssh":
			sc += 20
		case "hermes", "ssh":
			sc += 15
		}
		cands = append(cands, cand{agent: a, id: id, score: sc})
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
