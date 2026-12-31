package bastionssh

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"astrorder.dev/app-server/internal/pluginhost"
)

//go:embed SKILL.md
var bastionSkillMD string

// Skills exports the embedded Agent skill guide whenever bastion-ssh is enabled.
func (s *Service) Skills() []pluginhost.PluginSkillEntry {
	return []pluginhost.PluginSkillEntry{
		{
			PluginID:    PluginID,
			Name:        "astrorder-bastion-ssh",
			DisplayName: "SSH 桥接终端排障",
			Description: "当用户已通过官方 Xshell / SecureCRT 桥接脚本（或 PuTTY 桥接）在星序中接入远程服务器 SSH 终端时，查询在线主机、读取终端输出，或在决策模型只读校验与人工审批护栏保护下直接执行运维排障命令与多行只读脚本。",
			Content:     bastionSkillMD,
		},
	}
}

// Manifest declares the builtin Bastion SSH plugin metadata, Sidecar panel, and Agent capabilities.
func (s *Service) Manifest() pluginhost.Manifest {
	defaultEnabled := false
	return pluginhost.Manifest{
		SchemaVersion:  1,
		ID:             PluginID,
		Name:           "SSH 桥接",
		Version:        "1.0.0",
		Category:       "development",
		Description:    "将官方 Xshell / SecureCRT（及可选 PuTTY）中已登录的远程 SSH 终端实时桥接至星序侧边工作台：兼容直连、跳板机与各类单点登录环境，支持代码块纯净命令一键执行、结果回传 Agent、决策模型智能校验多行只读脚本自动放行与非只读/高危命令强审批。",
		Author:         "Astrorder",
		Icon:           "xshell-bridge",
		DefaultEnabled: &defaultEnabled,
		Permissions: []string{
			pluginhost.PermNetworkOutbound,
			pluginhost.PermStorageKV,
			pluginhost.PermAgentCapabilities,
			pluginhost.PermUISlots,
		},
		Backend: pluginhost.BackendSpec{
			Type: pluginhost.BackendTypeBuiltin,
		},
		Settings: pluginhost.SettingsSpec{
			Mode: pluginhost.SettingsModeCustomUI,
		},
		Contributes: pluginhost.ContributesSpec{
			UISlots: []pluginhost.UISlotContribution{
				{
					Slot:  "sidecar.welcome_menu",
					ID:    "bastion-ssh-welcome-entry",
					Label: "SSH 桥接",
					Icon:  "xshell-bridge",
					OnClick: &pluginhost.SlotClickAction{
						OpenPanel: PanelID,
					},
				},
			},
			SidecarPanels: []pluginhost.SidecarPanelContribution{
				{
					ID:         PanelID,
					Title:      "SSH 桥接",
					BadgeLabel: "[SSH 桥接]",
					TabColor:   "#0f766e",
					MediaType:  MediaType,
					Icon:       "xshell-bridge",
				},
			},
			AgentCapabilities: []pluginhost.AgentCapabilityContribution{
				{
					ID:       "list_sessions",
					CLIAlias: []string{"bastion", "sessions"},
					Summary:  "List currently connected company bastion SSH terminal sessions in Astrorder (session_id, title, host, username, state, recent output preview). Never exposes credentials.",
				},
				{
					ID:       "exec",
					CLIAlias: []string{"bastion", "exec"},
					Summary:  "Execute a shell command or diagnostic script inside an active company bastion SSH terminal session and return ANSI-stripped output + exit_code. Strictly obeys the user's approval policy: in readonly_auto mode, simple read-only commands execute immediately and multi-line/complex scripts are audited by Astrorder's Decision Model before auto-running; any mutating, dangerous, or uncertain command automatically pops up an interactive human approval card.",
					InputSchema: map[string]any{
						"command":     "required shell command to run inside the bastion terminal",
						"session_id":  "optional bastion session_id from ext.bastion-ssh.list_sessions (defaults to the most recently active connected session)",
						"timeout_sec": "optional timeout in seconds (default 60, max 300)",
					},
					RequiresCaller: true,
				},
				{
					ID:       "read_output",
					CLIAlias: []string{"bastion", "tail"},
					Summary:  "Read the last N lines of ANSI-stripped terminal output from an active bastion SSH session without sending any command.",
					InputSchema: map[string]any{
						"session_id": "optional bastion session_id (defaults to the most recently active connected session)",
						"lines":      "optional number of trailing lines to read (default 40, max 200)",
					},
				},
			},
		},
	}
}

// ServeExtension serves browser-authenticated HTTP routes under /api/v1/ext/bastion-ssh/*.
func (s *Service) ServeExtension(w http.ResponseWriter, r *http.Request, subpath string) {
	clean := "/" + strings.Trim(subpath, "/")

	switch {
	case clean == "/status" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, s.StatusSnapshot())
		return

	case clean == "/active-chat" && r.Method == http.MethodPost:
		var body struct {
			AgentID      string `json:"agent_id"`
			SessionID    string `json:"session_id"`
			SessionTitle string `json:"session_title"`
			ClientKind   string `json:"client_kind"`
			Focused      *bool  `json:"focused,omitempty"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&body); err != nil {
			writeJSONError(w, http.StatusBadRequest, "活动会话参数无效")
			return
		}
		focused := true
		if body.Focused != nil {
			focused = *body.Focused
		}
		s.SetActiveChatSessionWithClient(body.AgentID, body.SessionID, body.SessionTitle, body.ClientKind, focused)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return

	case clean == "/bridge/download" && r.Method == http.MethodPost:
		exePath, err := s.EnsureBridgeExecutable(r.Context())
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		snap := s.StatusSnapshot()
		snap["bridge_exe_path"] = exePath
		snap["bridge_exe_installed"] = true
		writeJSON(w, http.StatusOK, snap)
		return

	case clean == "/config" && r.Method == http.MethodPut:
		var cfg Config
		if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&cfg); err != nil {
			writeJSONError(w, http.StatusBadRequest, "配置 JSON 格式无效")
			return
		}
		updated, err := s.UpdateConfig(r.Context(), cfg)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "config": updated})
		return

	case clean == "/sessions" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"items": s.ListSessions()})
		return

	case clean == "/approvals" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"items": s.ListPendingApprovals()})
		return

	case clean == "/audit" && r.Method == http.MethodGet:
		s.mu.RLock()
		items := append([]AuditEntry(nil), s.audit...)
		s.mu.RUnlock()
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
		return

	case strings.HasPrefix(clean, "/approvals/") && strings.HasSuffix(clean, "/decide") && r.Method == http.MethodPost:
		id := strings.TrimSuffix(strings.TrimPrefix(clean, "/approvals/"), "/decide")
		id = strings.Trim(id, "/")
		var body struct {
			Approve bool `json:"approve"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&body); err != nil {
			writeJSONError(w, http.StatusBadRequest, "审批参数无效")
			return
		}
		item, err := s.DecideApproval(id, body.Approve)
		if err != nil {
			writeJSONError(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "approval": item})
		return

	case strings.HasPrefix(clean, "/sessions/"):
		rest := strings.TrimPrefix(clean, "/sessions/")
		parts := strings.Split(rest, "/")
		sessionID := strings.TrimSpace(parts[0])
		action := ""
		if len(parts) > 1 {
			action = parts[1]
		}
		if sessionID == "" {
			writeJSONError(w, http.StatusBadRequest, "缺少 session_id")
			return
		}
		switch {
		case action == "" && r.Method == http.MethodDelete:
			sess := s.getSession(sessionID)
			if sess == nil {
				writeJSONError(w, http.StatusNotFound, "堡垒机终端会话不存在")
				return
			}
			sess.Close("用户在星序中断开了连接")
			s.mu.Lock()
			delete(s.sessions, sessionID)
			s.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
			return

		case action == "bind" && r.Method == http.MethodPost:
			var body struct {
				AgentID      string `json:"agent_id"`
				SessionID    string `json:"session_id"`
				SessionTitle string `json:"session_title"`
				ClientKind   string `json:"client_kind"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&body); err != nil {
				writeJSONError(w, http.StatusBadRequest, "绑定会话参数无效")
				return
			}
			summary, err := s.BindSessionWithClient(r.Context(), sessionID, body.AgentID, body.SessionID, body.SessionTitle, body.ClientKind)
			if err != nil {
				writeJSONError(w, http.StatusNotFound, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "session": summary})
			return

		case action == "exec" && r.Method == http.MethodPost:
			var req ExecRequest
			if err := json.NewDecoder(io.LimitReader(r.Body, 128*1024)).Decode(&req); err != nil {
				writeJSONError(w, http.StatusBadRequest, "执行请求 JSON 格式无效")
				return
			}
			res, err := s.ExecuteForUser(r.Context(), sessionID, req)
			if err != nil {
				writeJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, res)
			return

		case action == "interrupt" && r.Method == http.MethodPost:
			sess := s.getSession(sessionID)
			if sess == nil {
				writeJSONError(w, http.StatusNotFound, "堡垒机终端会话不存在")
				return
			}
			if err := sess.Interrupt(); err != nil {
				writeJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
			return

		case action == "tail" && r.Method == http.MethodGet:
			sess := s.getSession(sessionID)
			if sess == nil {
				writeJSONError(w, http.StatusNotFound, "堡垒机终端会话不存在")
				return
			}
			lines := parsePositiveInt(r.URL.Query().Get("lines"), 60)
			if lines > 300 {
				lines = 300
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":         true,
				"session_id": sess.ID,
				"title":      sess.GetTitle(),
				"output":     sess.TailText(lines),
			})
			return
		}
	}

	writeJSONError(w, http.StatusNotFound, fmt.Sprintf("unknown bastion-ssh endpoint: %s %s", r.Method, clean))
}

// InvokeCapability executes Agent-invoked bastion-ssh.* capabilities.
func (s *Service) InvokeCapability(ctx context.Context, capabilityID string, input map[string]any) (any, error) {
	callerAgent, _ := input["caller_agent_id"].(string)
	callerAgent = strings.TrimSpace(callerAgent)
	if callerAgent == "" {
		if fallbackAgent, ok := input["agent_id"].(string); ok {
			callerAgent = strings.TrimSpace(fallbackAgent)
		}
	}
	callerSessionID, _ := input["caller_session_id"].(string)
	callerSessionID = strings.TrimSpace(callerSessionID)

	rawSessionID, _ := input["session_id"].(string)
	bastionSessionID := strings.TrimSpace(rawSessionID)
	// agentapi/extensions.go auto-fills input["session_id"] with the caller chat UUID when omitted;
	// treat that as "auto-select bound terminal for this chat session" rather than a bastion bs_* ID.
	if callerSessionID != "" && bastionSessionID == callerSessionID {
		bastionSessionID = ""
	}

	switch capabilityID {
	case "list_sessions":
		sessions, otherConnected := s.ListSessionsForChat(callerAgent, callerSessionID)
		connected := 0
		for _, item := range sessions {
			if item.State == "connected" {
				connected++
			}
		}
		res := map[string]any{
			"ok":              true,
			"connected_count": connected,
			"sessions":        sessions,
		}
		if otherConnected > 0 {
			res["other_session_connected_count"] = otherConnected
		}
		return res, nil

	case "read_output":
		lines := 40
		switch v := input["lines"].(type) {
		case float64:
			if int(v) > 0 {
				lines = int(v)
			}
		case int:
			if v > 0 {
				lines = v
			}
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
				lines = n
			}
		}
		if lines > 200 {
			lines = 200
		}
		sess, err := s.getSessionForChat(bastionSessionID, callerAgent, callerSessionID)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"ok":         true,
			"session_id": sess.ID,
			"title":      sess.GetTitle(),
			"host":       sess.Host,
			"output":     sess.TailText(lines),
		}, nil

	case "exec":
		command, _ := input["command"].(string)
		timeoutSec := 0
		switch v := input["timeout_sec"].(type) {
		case float64:
			timeoutSec = int(v)
		case int:
			timeoutSec = v
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
				timeoutSec = n
			}
		}
		res, err := s.ExecuteForAgentInChat(ctx, bastionSessionID, command, callerAgent, callerSessionID, timeoutSec)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"ok":              res.OK,
			"run_id":          res.RunID,
			"session_id":      res.SessionID,
			"command":         res.Command,
			"risk":            res.Risk,
			"decision":        res.Decision,
			"decision_reason": res.DecisionReason,
			"exit_code":       res.ExitCode,
			"timed_out":       res.TimedOut,
			"duration_ms":     res.DurationMS,
			"output":          res.Output,
		}, nil

	default:
		return nil, fmt.Errorf("unknown bastion-ssh capability %q", capabilityID)
	}
}

// CollectSignals satisfies pluginhost.BuiltinPlugin (bastion-ssh does not emit failure signals).
func (s *Service) CollectSignals(_ context.Context, _ string, _ pluginhost.SignalQuery) ([]pluginhost.SignalItem, error) {
	return nil, nil
}
