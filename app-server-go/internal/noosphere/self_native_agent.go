package noosphere

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/llmcompat"
	"astrorder.dev/app-server/internal/targetfs"
)

// Native Agent turns can run multi-step local tools inside noosphere-self/.
const selfNativeTurnTimeout = 5 * time.Minute

// SelfNativeTurnRequest is passed from noosphere to sessions.Handler.RunSelfAgentTurn
// without creating an import cycle between packages.
type SelfNativeTurnRequest struct {
	AgentID      string
	SessionID    string
	Workspace    string
	Prompt       string
	Provider     string
	Model        string
	Effort       string
	ApprovalMode string
	AllowWrite   bool
}

// SelfNativeTurnResult carries the assistant text and persistent private session ID.
type SelfNativeTurnResult struct {
	SessionID string
	Content   string
	Model     string
	Created   bool
}

type SelfNativeAgentRunner func(ctx context.Context, req SelfNativeTurnRequest) (SelfNativeTurnResult, error)
type SelfNativeAgentCloser func(ctx context.Context, agentID, sessionID string) error

type selfAgentOption struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	ConnectionID string `json:"connection_id,omitempty"`
	Status       string `json:"status,omitempty"`
}

type selfNativeTurnKey struct{}

type selfNativeTurnBinding struct {
	session    *selfSession
	allowWrite bool
}

func withSelfNativeTurn(ctx context.Context, s *selfSession, allowWrite bool) context.Context {
	if s == nil {
		return ctx
	}
	return context.WithValue(ctx, selfNativeTurnKey{}, &selfNativeTurnBinding{
		session:    s,
		allowWrite: allowWrite,
	})
}

func canonicalSelfAgentKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "codex", "codex-ssh":
		return "codex"
	case "antigravity", "antigravity-ssh", "agy":
		return "antigravity"
	case "hermes", "ssh-hermes", "hermes-ssh", "ssh":
		return "hermes"
	case "grok", "grok-ssh":
		return "grok"
	default:
		return ""
	}
}

func selfAgentDisplayName(row map[string]any, fallback string) string {
	if name, _ := row["name"].(string); strings.TrimSpace(name) != "" {
		return strings.TrimSpace(name)
	}
	return fallback
}

func (r *Repository) listAvailableSelfAgents(ctx context.Context) []selfAgentOption {
	if r == nil || r.store == nil {
		return nil
	}
	rows, err := r.store.ListAgents(ctx)
	if err != nil {
		return nil
	}
	out := make([]selfAgentOption, 0, len(rows))
	for _, row := range rows {
		id, _ := row["id"].(string)
		id = strings.TrimSpace(id)
		rawKind, _ := row["kind"].(string)
		kind := canonicalSelfAgentKind(rawKind)
		if id == "" || kind == "" {
			continue
		}
		connID, _ := row["connection_id"].(string)
		status, _ := row["status"].(string)
		out = append(out, selfAgentOption{
			ID:           id,
			Name:         selfAgentDisplayName(row, id),
			Kind:         kind,
			ConnectionID: strings.TrimSpace(connID),
			Status:       strings.TrimSpace(status),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func normalizeSelfApprovalMode(mode string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "":
		return "", true
	case "read_only", "readonly":
		return "read_only", true
	case "auto":
		return "auto", true
	case "full_access":
		return "full_access", true
	default:
		return "", false
	}
}

func (r *Repository) resolveSelfNativeAgentModel(ctx context.Context, s *selfSession) (aiprovider.ResolvedModel, bool) {
	aid := strings.TrimSpace(s.attention.AgentID)
	if aid == "" || r == nil || r.store == nil {
		return aiprovider.ResolvedModel{}, false
	}
	r.mu.Lock()
	hasRunner := r.selfAgentRun != nil
	r.mu.Unlock()
	if !hasRunner {
		return aiprovider.ResolvedModel{}, false
	}
	agent, err := r.store.GetAgent(ctx, aid)
	if err != nil || agent == nil {
		return aiprovider.ResolvedModel{}, false
	}
	rawKind, _ := agent["kind"].(string)
	kind := canonicalSelfAgentKind(rawKind)
	if kind == "" {
		return aiprovider.ResolvedModel{}, false
	}
	connID, _ := agent["connection_id"].(string)
	connID = strings.TrimSpace(connID)
	name := selfAgentDisplayName(agent, aid)
	prov := strings.TrimSpace(s.attention.AgentProvider)
	mdl := strings.TrimSpace(s.attention.AgentModel)
	eff := strings.TrimSpace(s.attention.AgentEffort)
	perm, _ := normalizeSelfApprovalMode(s.attention.ApprovalMode)
	s.attention.AgentKind = kind
	s.attention.AgentName = name
	label := fmt.Sprintf("原生 Agent · %s", name)
	if mdl != "" {
		label += " · " + mdl
	}
	if eff != "" && !strings.Contains(strings.ToLower(mdl), strings.ToLower(eff)) {
		label += " (" + eff + ")"
	}
	s.Model = label
	s.modelKey = fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join([]string{"native-agent", aid, kind, connID, prov, mdl, eff, perm}, "\x00"))))
	scope, _ := json.Marshal([]any{s.attention.Senses, s.Signals})
	s.Preview = fmt.Sprintf("%x", sha256.Sum256(append([]byte(s.evidenceHash+s.modelKey), scope...)))
	modelVal := mdl
	if modelVal == "" {
		modelVal = kind
	}
	return aiprovider.ResolvedModel{
		ProviderID:   "native-agent",
		ProviderName: name,
		Protocol:     llmcompat.ProtocolAgent,
		AgentID:      aid,
		Model:        modelVal,
		Reasoning:    eff,
	}, true
}

func (r *Repository) ensureSelfAgentWorkspace(ctx context.Context, connectionID string) (string, error) {
	resolver, dataDir := r.workspaceRuntime()
	cid := strings.TrimSpace(connectionID)
	if !isRemoteConnectionID(cid) {
		if err := r.ensureSelfWorkspace(); err != nil {
			return "", err
		}
		return filepath.Join(dataDir, "noosphere-self"), nil
	}
	if resolver == nil {
		return "", errors.New("远程连接文件系统不可用，无法创建心室目录")
	}
	managedRealmsRoot, baseHome, isPOSIX := ResolveManagedNoosphereRoot(ctx, r.store, dataDir, cid, "")
	if !isPOSIX || baseHome == "" || baseHome == "/tmp" || managedRealmsRoot == "" {
		return "", errors.New("无法解析远程主目录，拒绝在 /tmp 创建心室目录")
	}
	selfRoot := path.Join(baseHome, ".astrorder", "noosphere-self")
	resolved, err := resolver.Resolve(ctx, targetfs.ResolveRequest{
		Workspace:    baseHome,
		ConnectionID: cid,
		ExtraRoots:   []string{selfRoot},
	})
	if err != nil {
		return "", fmt.Errorf("无法连接远程文件系统：%w", err)
	}
	fs := resolved.FileSystem
	if _, _, err := ensureTargetFSPath(ctx, fs, true, baseHome, ".astrorder", "noosphere-self"); err != nil {
		return "", fmt.Errorf("创建远程心室目录失败：%w", err)
	}
	for _, sub := range []string{"study", "runs"} {
		if _, _, err := ensureTargetFSPath(ctx, fs, true, selfRoot, sub); err != nil {
			return "", fmt.Errorf("创建远程心室子目录失败：%w", err)
		}
	}
	guidePath := path.Join(selfRoot, "AGENTS.md")
	if _, exists, err := readTextFromTargetFS(ctx, fs, guidePath); err == nil && !exists {
		if _, err := fs.WriteAtomic(ctx, guidePath, bytes.NewReader([]byte(selfGuide)), 0o600); err != nil {
			return "", fmt.Errorf("写入远程心室指引失败：%w", err)
		}
	}
	return selfRoot, nil
}

func formatNativeSelfPrompt(messages []llmcompat.ChatMessage, approvalMode string, allowWrite bool) string {
	var b strings.Builder
	switch approvalMode {
	case "full_access":
		b.WriteString("你是星序「识海」数字分身，运行在专属私有工作空间 noosphere-self/ 中。当前已获完全访问授权，可自主使用工具查阅资料、读写书房文件与运行验证脚本；严禁修改无关生产项目或代表用户对外发消息/交易。完成后请严格按以下指令输出最终回复（若指令要求 JSON，则仅输出一个完整有效的 JSON 对象，不要附加解释）。\n")
	case "auto":
		b.WriteString("你是星序「识海」数字分身，运行在专属私有工作空间 noosphere-self/ 中。你的私人书房目录是当前目录下的 study/；可以按需使用工具查阅资料、编写并在本目录内验证实验，严禁修改此目录以外的任何生产项目或对外发消息/交易。完成后请严格按以下指令输出最终回复（若指令要求 JSON，则仅输出一个完整有效的 JSON 对象，不要附加解释）。\n")
	default:
		if allowWrite && approvalMode == "" {
			b.WriteString("你是星序「识海」数字分身，运行在专属私有工作空间 noosphere-self/ 中。你的私人书房目录是当前目录下的 study/；可以按需使用工具查阅资料、编写并在本目录内验证实验，严禁修改此目录以外的任何生产项目或对外发消息/交易。完成后请严格按以下指令输出最终回复（若指令要求 JSON，则仅输出一个完整有效的 JSON 对象，不要附加解释）。\n")
		} else {
			b.WriteString("你是星序「识海」数字分身，运行在专属私有工作空间 noosphere-self/ 中。本轮为只读思考，不要修改本地文件，不要执行有副作用的外部操作。请严格按以下指令输出最终回复（若指令要求 JSON，则仅输出一个完整有效的 JSON 对象，不要附加解释）。\n")
		}
	}
	for _, m := range messages {
		content := strings.TrimSpace(m.Content)
		if content == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(m.Role)) {
		case "system":
			b.WriteString("\n【系统要求】\n")
			b.WriteString(content)
			b.WriteString("\n")
		case "assistant":
			b.WriteString("\n【此前回复】\n")
			b.WriteString(content)
			b.WriteString("\n")
		default:
			b.WriteString("\n【本轮资料与输入】\n")
			b.WriteString(content)
			b.WriteString("\n")
		}
	}
	return strings.TrimSpace(b.String())
}

func (r *Repository) runNativeSelfCompletion(ctx context.Context, model aiprovider.ResolvedModel, messages []llmcompat.ChatMessage) (string, error) {
	r.mu.Lock()
	runner := r.selfAgentRun
	r.mu.Unlock()
	if runner == nil {
		return "", fmt.Errorf("%w：原生 Agent 执行器未挂载", errSelfModel)
	}
	agent, err := r.store.GetAgent(ctx, model.AgentID)
	if err != nil || agent == nil {
		return "", fmt.Errorf("%w：绑定的原生 Agent 不存在", errSelfModel)
	}
	connID, _ := agent["connection_id"].(string)
	ws, err := r.ensureSelfAgentWorkspace(ctx, connID)
	if err != nil {
		return "", fmt.Errorf("%w：%s", errSelfModel, err.Error())
	}
	binding, _ := ctx.Value(selfNativeTurnKey{}).(*selfNativeTurnBinding)
	existingSID := ""
	allowWrite := false
	agentProv, agentModel, agentEffort, approvalMode := "", "", "", ""
	if binding != nil && binding.session != nil {
		existingSID = strings.TrimSpace(binding.session.attention.NativeSession)
		allowWrite = binding.allowWrite
		agentProv = strings.TrimSpace(binding.session.attention.AgentProvider)
		agentModel = strings.TrimSpace(binding.session.attention.AgentModel)
		agentEffort = strings.TrimSpace(binding.session.attention.AgentEffort)
		approvalMode, _ = normalizeSelfApprovalMode(binding.session.attention.ApprovalMode)
	}
	effectiveAllowWrite := allowWrite
	if approvalMode == "auto" || approvalMode == "full_access" {
		effectiveAllowWrite = true
	} else if approvalMode == "read_only" {
		effectiveAllowWrite = false
	}
	res, err := runner(ctx, SelfNativeTurnRequest{
		AgentID:      model.AgentID,
		SessionID:    existingSID,
		Workspace:    ws,
		Prompt:       formatNativeSelfPrompt(messages, approvalMode, allowWrite),
		Provider:     agentProv,
		Model:        agentModel,
		Effort:       agentEffort,
		ApprovalMode: approvalMode,
		AllowWrite:   effectiveAllowWrite,
	})
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("%w：原生 Agent 请求超时", errSelfModel)
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			return "", context.Canceled
		}
		return "", fmt.Errorf("%w：原生 Agent 执行失败", errSelfModel)
	}
	if binding != nil && binding.session != nil && strings.TrimSpace(res.SessionID) != "" {
		binding.session.attention.NativeSession = strings.TrimSpace(res.SessionID)
	}
	body := strings.TrimSpace(res.Content)
	if body == "" {
		return "", fmt.Errorf("%w：原生 Agent 返回空正文", errSelfModel)
	}
	return body, nil
}

func (r *Repository) closeNativeSelfSession(ctx context.Context, agentID, sessionID string) {
	aid := strings.TrimSpace(agentID)
	sid := strings.TrimSpace(sessionID)
	if aid == "" || sid == "" || r == nil {
		return
	}
	r.mu.Lock()
	closer := r.selfAgentClose
	r.mu.Unlock()
	if closer != nil {
		_ = closer(ctx, aid, sid)
	}
}
