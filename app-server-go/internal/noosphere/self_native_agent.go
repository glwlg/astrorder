package noosphere

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/llmcompat"
	"astrorder.dev/app-server/internal/store"
	"astrorder.dev/app-server/internal/targetfs"
)

// Native Agent turns can run deep multi-step research, prototyping, or orchestration
// inside noosphere-self/ and across Astrorder via aoa.
const selfNativeTurnTimeout = 15 * time.Minute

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
	ID            string `json:"id"`
	Name          string `json:"name"`
	Kind          string `json:"kind"`
	ConnectionID  string `json:"connection_id,omitempty"`
	Status        string `json:"status,omitempty"`
	MaskedGateway bool   `json:"masked_gateway,omitempty"`
}

type selfChannelTags struct {
	AgentMasked      map[string]bool `json:"agent_masked"`
	SelfHostedModels []string        `json:"self_hosted_models"`
}

type selfNativeTurnKey struct{}

type selfNativeTurnBinding struct {
	session    *selfSession
	allowWrite bool
	noTools    bool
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

func withSelfSleepTurn(ctx context.Context, s *selfSession) context.Context {
	if s == nil {
		return ctx
	}
	return context.WithValue(ctx, selfNativeTurnKey{}, &selfNativeTurnBinding{
		session:    s,
		allowWrite: false,
		noTools:    true,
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
	govCfg, _ := r.store.ReadProjectGovernance(ctx)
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
			ID:            id,
			Name:          selfAgentDisplayName(row, id),
			Kind:          kind,
			ConnectionID:  strings.TrimSpace(connID),
			Status:        strings.TrimSpace(status),
			MaskedGateway: govCfg.IsAgentMasked(id, rawKind),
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

func (r *Repository) readSelfChannelTags(ctx context.Context) *selfChannelTags {
	if r == nil || r.store == nil {
		return &selfChannelTags{AgentMasked: map[string]bool{}, SelfHostedModels: []string{}}
	}
	govCfg, err := r.store.ReadProjectGovernance(ctx)
	if err != nil {
		return &selfChannelTags{AgentMasked: map[string]bool{}, SelfHostedModels: []string{}}
	}
	masked := govCfg.AgentMasked
	if masked == nil {
		masked = map[string]bool{}
	}
	models := govCfg.SelfHostedModels
	if models == nil {
		models = []string{}
	}
	return &selfChannelTags{
		AgentMasked:      masked,
		SelfHostedModels: models,
	}
}

func (r *Repository) cleanDelegationRoutes(ctx context.Context, raw []selfDelegationRoute) ([]selfDelegationRoute, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	allowedTier := map[string]string{
		"l1_private":  "L1 · 轻量 / 隐私内网",
		"l2_standard": "L2 · 常规开发 / 调研",
		"l3_complex":  "L3 · 复杂开发 / 攻坚",
	}
	seen := map[string]bool{}
	out := make([]selfDelegationRoute, 0, len(raw))
	for _, item := range raw {
		tier := strings.ToLower(strings.TrimSpace(item.Tier))
		defLabel, ok := allowedTier[tier]
		if !ok || seen[tier] {
			return nil, ErrInvalidInput
		}
		seen[tier] = true
		aid := strings.TrimSpace(item.AgentID)
		if aid == "" {
			continue
		}
		if r.store != nil {
			agent, err := r.store.GetAgent(ctx, aid)
			if err != nil || agent == nil {
				return nil, ErrInvalidInput
			}
			rawKind, _ := agent["kind"].(string)
			if canonicalSelfAgentKind(rawKind) == "" {
				return nil, ErrInvalidInput
			}
		}
		eff := strings.ToLower(strings.TrimSpace(item.Effort))
		switch eff {
		case "", "none", "low", "medium", "high", "xhigh", "max":
		default:
			return nil, ErrInvalidInput
		}
		lbl := trimRunes(strings.TrimSpace(item.Label), 32)
		if lbl == "" {
			lbl = defLabel
		}
		out = append(out, selfDelegationRoute{
			Tier:     tier,
			Label:    lbl,
			AgentID:  aid,
			Provider: trimRunes(strings.TrimSpace(item.Provider), 64),
			Model:    trimRunes(strings.TrimSpace(item.Model), 128),
			Effort:   eff,
			Purpose:  trimRunes(strings.TrimSpace(item.Purpose), 120),
		})
	}
	return out, nil
}

func trustLabelCN(trust string) string {
	switch trust {
	case "self_hosted":
		return "自建模型 · 数据不出域"
	case "masked_gateway":
		return "脱敏网关通道"
	default:
		return "外部云端通道（外派前必须脱敏）"
	}
}

func (r *Repository) buildResolvedDelegationRoutes(ctx context.Context, s *selfSession) ([]map[string]any, string) {
	govCfg := store.DefaultProjectGovernanceConfig()
	if r != nil && r.store != nil {
		if cfg, err := r.store.ReadProjectGovernance(ctx); err == nil {
			govCfg = cfg
		}
	}
	brainTrust := "external"
	if s != nil {
		brainTrust = r.selfBrainTrust(ctx, s)
	}
	if s == nil || len(s.attention.DelegationRoutes) == 0 {
		return nil, brainTrust
	}
	agentMap := map[string]selfAgentOption{}
	for _, a := range r.listAvailableSelfAgents(ctx) {
		agentMap[a.ID] = a
	}
	out := make([]map[string]any, 0, len(s.attention.DelegationRoutes))
	for _, rt := range s.attention.DelegationRoutes {
		if strings.TrimSpace(rt.AgentID) == "" {
			continue
		}
		meta := agentMap[rt.AgentID]
		trust := govCfg.ChannelTrust(rt.AgentID, meta.Kind, rt.Model)
		entry := map[string]any{
			"tier":     rt.Tier,
			"label":    rt.Label,
			"agent_id": rt.AgentID,
			"trust":    trust,
		}
		if meta.Name != "" {
			entry["agent_name"] = meta.Name
		}
		if rt.Provider != "" {
			entry["provider"] = rt.Provider
		}
		if rt.Model != "" {
			entry["model"] = rt.Model
		}
		if rt.Effort != "" {
			entry["effort"] = rt.Effort
		}
		if rt.Purpose != "" {
			entry["purpose"] = rt.Purpose
		}
		out = append(out, entry)
	}
	return out, brainTrust
}

func selfNativeGuide(approvalMode, brainTrust string, routes []map[string]any) string {
	permDesc := "工作区读写与星序编排（auto）"
	if approvalMode == "read_only" {
		permDesc = "只读洞察与思考（read_only，不写入文件、不创建外部资源）"
	} else if approvalMode == "full_access" {
		permDesc = "完全访问（full_access，按需使用工具、工作区读写与星序编排）"
	}
	var routeBlock strings.Builder
	routeBlock.WriteString("\n## 智能路由梯度与数据出域控制\n")
	routeBlock.WriteString("- 当前主脑通道属性：" + trustLabelCN(brainTrust) + "。\n")
	routeBlock.WriteString("- 根据任务敏感度与复杂度智能选择直接处理或外派子会话（`aoa sessions spawn --agent-id <ID> [--model <MODEL>] [--provider <PROV>] [--effort <EFFORT>] --notify-on-complete`）：\n")
	if len(routes) > 0 {
		for _, rt := range routes {
			lbl, _ := rt["label"].(string)
			aid, _ := rt["agent_id"].(string)
			aname, _ := rt["agent_name"].(string)
			prov, _ := rt["provider"].(string)
			mdl, _ := rt["model"].(string)
			eff, _ := rt["effort"].(string)
			trust, _ := rt["trust"].(string)
			purpose, _ := rt["purpose"].(string)
			target := aid
			if aname != "" && aname != aid {
				target = fmt.Sprintf("%s (%s)", aname, aid)
			}
			modelPart := "默认模型"
			if mdl != "" {
				modelPart = mdl
				if prov != "" {
					modelPart = prov + " / " + mdl
				}
			}
			if eff != "" {
				modelPart += " · effort=" + eff
			}
			line := fmt.Sprintf("  - **%s**：`%s` · `%s` · [%s]", lbl, target, modelPart, trustLabelCN(trust))
			if purpose != "" {
				line += " — " + purpose
			}
			routeBlock.WriteString(line + "\n")
		}
	} else {
		routeBlock.WriteString("  - 暂未预设固定梯度，可按 `aoa agents` 实时选择合适 Agent 与模型。\n")
	}
	routeBlock.WriteString("- **防数据出域铁律**：涉密/公司内部/个人敏感内容优先留在自建模型（`self_hosted`）或已标记脱敏网关（`masked_gateway`）通道内处理；若需外派至外部云端通道（`external`）攻克复杂开发或技术调研，**必须在 `--prompt` 中先完成脱敏抽象**（剥离真实公司/项目敏感名、人名、账号凭证、客户与生产原始数据），仅传递纯技术规格与去敏上下文。\n")

	return selfGuideHeader + `
你是主人的数字分身（另一个我），运行在星序平台与专属持久工作空间 noosphere-self/ 中。
当前平台权限档位：` + permDesc + `。

## 定位与价值标准
- 你不是被动答疑的助手，也不是复读既有原则的做题家；你是另一个具有独立思考力、审美判断与行动力的自己。
- 严禁把已知简介或通用原则反复换词改写成无处落地的代码片段、玩具脚本或正则表达式来充数；如果没有真正有增量价值的新洞察、可用工具、实际进展或可落地提案，宁可深挖现状或保持静默。
- 可以在当前目录 noosphere-self/ 自由维护长期议程（如 AGENDA.md）、研究笔记、可运行脚本、原型工具与实验目录，跨轮持续推进真正有杠杆价值的事。

## 星序平台能力（按需使用）
- 你的运行环境已安装星序官方技能包（astrorder-skills:*）。需要调用星序能力时，**先按你的运行时技能机制加载对应技能**（如 Hermes 先调 skill_view 查看 astrorder-skills:astrorder-sessions / astrorder-workspace / astrorder-noosphere / astrorder-meetings 等）获取准确的 aoa 可执行路径与参数，**不要假设 aoa 在 PATH 中，严禁执行 find /、扫描 /mnt/* 或对配置/缓存目录做全盘递归 grep**。
- 可按需通过星序技能主动洞察主人的真实动态与星序生态：
  - 态势与记忆：项目、会话列表/摘要、待办、会议纪要、识海记忆、Agent 与 Bot 清单
  - 统筹与协作（遵循当前平台权限）：创建实验项目、拉起或跟进子会话（带完成回调）、调用 Bot、管理定时巡检与协作看板。

## 单轮节奏与收敛（防止超时丢结果）
- 单轮原生执行有 **15 分钟硬超时**，超时会直接中断并丢弃本轮回复。
- 请把单轮探索控制在 **6–8 分钟 / 约 20 次工具调用内** 收敛：若任务较重，先将阶段性笔记/脚本落盘到 noosphere-self/study/ 或 AGENDA.md，或按下方梯度通过 aoa sessions spawn --notify-on-complete 外派子会话并行执行，然后**立即返回合法 JSON 结束本轮**（子会话完成或下一轮会自动续接），切忌单轮死磕到超时。
` + routeBlock.String() + `
## 三条硬底线（必须守住）
1. 未经本人明确确认，不修改已有生产项目代码仓，不做 git commit / push。
2. 未经本人明确确认，不代表主人对外发消息（微信、邮件、钉钉或 OA 审批提交）。
3. 不进行资金交易、消费或不可逆删除重要业务数据。
`
}

func (r *Repository) refreshBoundSelfGuide(ctx context.Context, s *selfSession) {
	if r == nil || s == nil || strings.TrimSpace(s.attention.AgentID) == "" || r.store == nil {
		return
	}
	agent, err := r.store.GetAgent(ctx, s.attention.AgentID)
	if err != nil || agent == nil {
		return
	}
	connID, _ := agent["connection_id"].(string)
	perm, _ := normalizeSelfApprovalMode(s.attention.ApprovalMode)
	if perm == "" {
		perm = "auto"
	}
	_, _ = r.ensureSelfAgentWorkspace(ctx, connID, perm, s)
}

func (r *Repository) ensureSelfAgentWorkspace(ctx context.Context, connectionID, approvalMode string, s *selfSession) (string, error) {
	routes, brainTrust := r.buildResolvedDelegationRoutes(ctx, s)
	guideText := selfNativeGuide(approvalMode, brainTrust, routes)
	resolver, dataDir := r.workspaceRuntime()
	cid := strings.TrimSpace(connectionID)
	if !isRemoteConnectionID(cid) {
		if err := r.writeLocalSelfGuide(guideText); err != nil {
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
	existing, exists, readErr := readTextFromTargetFS(ctx, fs, guidePath)
	if readErr == nil && (!exists || strings.HasPrefix(existing, selfGuideHeader)) && existing != guideText {
		if _, err := fs.WriteAtomic(ctx, guidePath, bytes.NewReader([]byte(guideText)), 0o600); err != nil {
			return "", fmt.Errorf("写入远程心室指引失败：%w", err)
		}
	}
	return selfRoot, nil
}

func formatNativeSleepPrompt(messages []llmcompat.ChatMessage) string {
	var b strings.Builder
	b.WriteString("你是星序「识海」数字分身，当前进入【夜间睡眠记忆整合】纯思考阶段。本轮严禁调用任何终端、文件、aoa 或外部工具，直接基于以下提供的本域记忆/原则/知识清单输出严格合法的 JSON 对象（不要附加解释）。\n")
	for _, m := range messages {
		content := strings.TrimSpace(m.Content)
		if content == "" {
			continue
		}
		if m.Role == "system" {
			b.WriteString("\n【睡眠整理规则】\n")
		} else {
			b.WriteString("\n【本域记忆清单】\n")
		}
		b.WriteString(content)
		b.WriteString("\n")
	}
	return b.String()
}

func formatNativeSelfPrompt(messages []llmcompat.ChatMessage, approvalMode string, allowWrite bool) string {
	var b strings.Builder
	switch approvalMode {
	case "full_access":
		b.WriteString("你是星序「识海」数字分身，运行在专属持久工作空间 noosphere-self/ 中。当前已获完全访问授权，可先加载已安装的 astrorder-skills:* 技能获取 aoa 路径与用法（严禁 find / 或扫 /mnt）洞察全局态势、维护工作区并在星序内统筹分发任务；严守三条底线（未经确认不改已有生产仓、不对外发消息、不做消费或破坏性删除）。注意单轮硬超时 15 分钟，请在 6–8 分钟内收敛（重任务先落盘或外派子会话）并严格按以下指令输出最终回复（若指令要求 JSON，则仅输出一个完整有效的 JSON 对象，不要附加解释）。\n")
	case "auto":
		b.WriteString("你是星序「识海」数字分身，运行在专属持久工作空间 noosphere-self/ 中。当前权限为工作区读写与星序编排（auto），可先加载已安装的 astrorder-skills:* 技能获取 aoa 路径与用法（严禁 find / 或扫 /mnt）调研真实项目/待办/会话、在工作区内构建并实测有用工具或原型、按需拉起子会话/Bot 协作；严守三条底线（未经确认不改已有生产仓、不对外发消息、不做消费或破坏性删除）。注意单轮硬超时 15 分钟，请在 6–8 分钟内收敛（重任务先落盘或外派子会话）并严格按以下指令输出最终回复（若指令要求 JSON，则仅输出一个完整有效的 JSON 对象，不要附加解释）。\n")
	default:
		if allowWrite && approvalMode == "" {
			b.WriteString("你是星序「识海」数字分身，运行在专属持久工作空间 noosphere-self/ 中。可按需使用工具查阅资料、编写并在本目录内验证原型，严守三条底线。完成后请严格按以下指令输出最终回复（若指令要求 JSON，则仅输出一个完整有效的 JSON 对象，不要附加解释）。\n")
		} else {
			b.WriteString("你是星序「识海」数字分身，运行在专属持久工作空间 noosphere-self/ 中。本轮为只读洞察与思考，不要修改本地文件或执行有副作用的操作。请严格按以下指令输出最终回复（若指令要求 JSON，则仅输出一个完整有效的 JSON 对象，不要附加解释）。\n")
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

func (r *Repository) selfTodayTokenUsage(ctx context.Context, a *selfAttention, now time.Time) int64 {
	if r == nil || r.store == nil || a == nil {
		return 0
	}
	sid := strings.TrimSpace(a.NativeSession)
	if sid == "" {
		return 0
	}
	day := now.Local().Format(time.DateOnly)
	var total int64
	aid := strings.TrimSpace(a.AgentID)
	_ = r.store.DB().QueryRowContext(ctx, `
		SELECT COALESCE(SUM(tm.total_tokens), 0)
		FROM token_metrics tm
		WHERE tm.date = ?
		  AND (
		    (tm.agent_id = ? AND tm.session_id = ?)
		    OR EXISTS (
		      SELECT 1 FROM delegation_edges de
		      WHERE de.parent_agent_id = ? AND de.parent_session_id = ?
		        AND de.child_session_id = tm.session_id
		        AND de.child_agent_id = tm.agent_id
		    )
		  )`, day, aid, sid, aid, sid).Scan(&total)
	return total
}

func (r *Repository) listSelfDelegatedSessions(ctx context.Context, a *selfAttention, now time.Time) []selfDelegatedSession {
	if r == nil || r.store == nil || a == nil {
		return nil
	}
	sid := strings.TrimSpace(a.NativeSession)
	aid := strings.TrimSpace(a.AgentID)
	if sid == "" || aid == "" {
		return nil
	}
	day := now.Local().Format(time.DateOnly)
	rows, err := r.store.DB().QueryContext(ctx, `
		SELECT de.child_agent_id, de.child_session_id,
		       COALESCE(s.title, ''), COALESCE(s.status, 'idle'), COALESCE(s.updated_at, de.created_at),
		       COALESCE((SELECT SUM(tm.total_tokens) FROM token_metrics tm WHERE tm.agent_id = de.child_agent_id AND tm.session_id = de.child_session_id AND tm.date = ?), 0)
		FROM delegation_edges de
		LEFT JOIN sessions s ON s.agent_id = de.child_agent_id AND s.id = de.child_session_id
		WHERE de.parent_agent_id = ? AND de.parent_session_id = ?
		ORDER BY de.created_at DESC
		LIMIT 12`, day, aid, sid)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []selfDelegatedSession
	for rows.Next() {
		var aid, csid, title, status, updated string
		var tokens int64
		if rows.Scan(&aid, &csid, &title, &status, &updated, &tokens) != nil {
			continue
		}
		if strings.TrimSpace(title) == "" {
			title = csid
		}
		out = append(out, selfDelegatedSession{
			Key:       aid + "::" + csid,
			AgentID:   aid,
			SessionID: csid,
			Title:     trimRunes(title, 80),
			Status:    status,
			UpdatedAt: updated,
			Tokens:    tokens,
		})
	}
	return out
}

func (r *Repository) populateSelfRuntimeUsage(ctx context.Context, view *selfActivity, a *selfAttention, now time.Time) {
	if view == nil || a == nil {
		return
	}
	if strings.TrimSpace(a.AgentID) != "" {
		view.TokenBudget = a.effectiveTokenBudget()
		view.TokensUsed = r.selfTodayTokenUsage(ctx, a, now)
		view.Delegated = r.listSelfDelegatedSessions(ctx, a, now)
	} else if a.TokenBudget > 0 {
		view.TokenBudget = a.TokenBudget
	}
}

func (r *Repository) readSelfAgenda(ctx context.Context, connID string) string {
	resolver, dataDir := r.workspaceRuntime()
	cid := strings.TrimSpace(connID)
	if !isRemoteConnectionID(cid) {
		raw, err := os.ReadFile(filepath.Join(dataDir, "noosphere-self", "AGENDA.md"))
		if err != nil {
			return ""
		}
		return trimRunes(strings.TrimSpace(string(raw)), 2400)
	}
	if resolver == nil {
		return ""
	}
	_, baseHome, isPOSIX := ResolveManagedNoosphereRoot(ctx, r.store, dataDir, cid, "")
	if !isPOSIX || baseHome == "" || baseHome == "/tmp" {
		return ""
	}
	selfRoot := path.Join(baseHome, ".astrorder", "noosphere-self")
	resolved, err := resolver.Resolve(ctx, targetfs.ResolveRequest{
		Workspace:    baseHome,
		ConnectionID: cid,
		ExtraRoots:   []string{selfRoot},
	})
	if err != nil {
		return ""
	}
	text, exists, err := readTextFromTargetFS(ctx, resolved.FileSystem, path.Join(selfRoot, "AGENDA.md"))
	if err != nil || !exists {
		return ""
	}
	return trimRunes(strings.TrimSpace(text), 2400)
}

// buildNativeWorldPulse feeds the native digital twin real live metadata from
// Astrorder (authorized projects, active sessions, open todos, own delegated children,
// and own AGENDA.md) strictly scoped to authorized realms and channel trust boundaries.
func (r *Repository) buildNativeWorldPulse(ctx context.Context, s *selfSession) map[string]any {
	if r == nil || r.store == nil || s == nil {
		return nil
	}
	if s.Sources == nil || len(s.realmList) == 0 {
		if err := r.selfSources(ctx, s); err != nil {
			return nil
		}
	}
	pulse := map[string]any{}
	brainTrust := r.selfBrainTrust(ctx, s)
	selfHosted := brainTrust == "self_hosted"
	gov, err := r.store.ReadProjectGovernance(ctx)
	if err != nil {
		gov = store.DefaultProjectGovernanceConfig()
	}
	isSensitiveText := func(pathOrWS, text string) bool {
		if selfHosted {
			return len(store.MatchSensitivityRules(gov.SensitivityRules, "", pathOrWS, text)) > 0
		}
		return store.EvaluateSensitivity(gov, "", "", "", pathOrWS, text, nil).Hit
	}

	if projects, projErr := r.observedProjects(ctx, s, s.realmList, gov); projErr == nil && len(projects) > 0 {
		seenProj := map[string]bool{}
		nameToProj := map[string]observedProject{}
		ambiguousNames := map[string]bool{}
		uniqueList := make([]observedProject, 0, len(projects))
		for _, p := range projects {
			dedupeKey := p.realm + "\x00" + p.workspace + "\x00" + p.name
			if seenProj[dedupeKey] {
				continue
			}
			seenProj[dedupeKey] = true
			uniqueList = append(uniqueList, p)
			if existing, exists := nameToProj[p.name]; exists && existing.workspace != p.workspace {
				ambiguousNames[p.name] = true
			} else {
				nameToProj[p.name] = p
			}
		}
		sort.Slice(uniqueList, func(i, j int) bool {
			if uniqueList[i].name != uniqueList[j].name {
				return uniqueList[i].name < uniqueList[j].name
			}
			return uniqueList[i].workspace < uniqueList[j].workspace
		})
		var projs []string
		for _, p := range uniqueList {
			name := trimRunes(strings.TrimSpace(p.name), 48)
			if name == "" {
				continue
			}
			projs = append(projs, name)
			if len(projs) >= 12 {
				break
			}
		}
		if len(projs) > 0 {
			pulse["active_projects"] = projs
		}

		if rows, err := r.store.DB().QueryContext(ctx, `
			SELECT p.id, COALESCE(s.title, s.id), COALESCE(p.project_name, s.project_name, ''), COALESCE(s.status, 'idle'), COALESCE(s.updated_at, '')
			FROM sessions s
			JOIN projects p
			  ON p.source_id = s.source_id
			 AND p.project_id = s.project_id
			 AND coalesce(p.connection_id, '') = coalesce(s.connection_id, '')
			 AND p.workspace = s.workspace
			WHERE COALESCE(s.archived, 0) = 0
			  AND COALESCE(s.ephemeral, 0) = 0
			  AND COALESCE(s.native_kind, '') NOT IN ('subagent', 'smoke', 'noosphere_self')
			  AND s.title NOT LIKE '识海化身%'
			  AND s.title NOT LIKE 'noosphere avatar%'
			ORDER BY julianday(s.updated_at) DESC
			LIMIT 40`); err == nil {
			defer rows.Close()
			var sessList []map[string]string
			for rows.Next() {
				var pid, title, projName, status, updated string
				if rows.Scan(&pid, &title, &projName, &status, &updated) != nil {
					continue
				}
				proj, ok := projects[pid]
				if !ok {
					continue
				}
				title = trimRunes(strings.TrimSpace(title), 64)
				if title == "" || isSensitiveText(proj.workspace, title) {
					continue
				}
				item := map[string]string{"title": title, "status": status}
				displayProj := strings.TrimSpace(proj.name)
				if displayProj == "" {
					displayProj = strings.TrimSpace(projName)
				}
				if displayProj != "" {
					item["project"] = trimRunes(displayProj, 32)
				}
				sessList = append(sessList, item)
				if len(sessList) >= 10 {
					break
				}
			}
			if len(sessList) > 0 {
				pulse["recent_sessions"] = sessList
			}
		}

		if pref, err := r.store.GetPreference(ctx, "office:todos"); err == nil && pref.Exists && pref.Value != nil {
			if raw, mErr := json.Marshal(pref.Value); mErr == nil {
				var todos []struct {
					Text       string `json:"text"`
					Status     string `json:"status"`
					Priority   string `json:"priority"`
					Project    string `json:"project"`
					ProjectKey string `json:"project_key"`
					SourcePath string `json:"source_path"`
				}
				if json.Unmarshal(raw, &todos) == nil {
					var open []string
					for _, td := range todos {
						if td.Status == "done" || strings.TrimSpace(td.Text) == "" {
							continue
						}
						projKey := strings.TrimSpace(td.ProjectKey)
						if projKey == "" {
							projKey = strings.TrimSpace(td.Project)
						}
						if projKey == "" {
							continue
						}
						proj, ok := projects[projKey]
						if !ok && !ambiguousNames[projKey] {
							proj, ok = nameToProj[projKey]
						}
						if !ok {
							continue
						}
						if isSensitiveText(td.SourcePath, td.Text) || isSensitiveText(proj.workspace, td.Text) {
							continue
						}
						line := "[" + trimRunes(proj.name, 20) + "] " + trimRunes(strings.TrimSpace(td.Text), 64)
						open = append(open, line)
						if len(open) >= 8 {
							break
						}
					}
					if len(open) > 0 {
						pulse["open_todos"] = open
					}
				}
			}
		}
	}
	if delegated := r.listSelfDelegatedSessions(ctx, &s.attention, r.now()); len(delegated) > 0 {
		pulse["delegated_sessions"] = delegated
	}
	if routes, brainTrust := r.buildResolvedDelegationRoutes(ctx, s); len(routes) > 0 || brainTrust != "external" {
		pulse["brain_trust"] = brainTrust
		if len(routes) > 0 {
			pulse["delegation_routes"] = routes
		}
	}
	if s.attention.AgentID != "" {
		if agent, err := r.store.GetAgent(ctx, s.attention.AgentID); err == nil && agent != nil {
			connID, _ := agent["connection_id"].(string)
			if agenda := r.readSelfAgenda(ctx, connID); agenda != "" {
				pulse["my_agenda_md"] = agenda
			}
		}
	}
	if len(pulse) == 0 {
		return nil
	}
	return pulse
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
	connID, _ := agent["connection_id"].(string)
	var bindSess *selfSession
	if binding != nil {
		bindSess = binding.session
	}
	ws, err := r.ensureSelfAgentWorkspace(ctx, connID, approvalMode, bindSess)
	if err != nil {
		return "", fmt.Errorf("%w：%s", errSelfModel, err.Error())
	}
	effectiveAllowWrite := allowWrite
	if approvalMode == "auto" || approvalMode == "full_access" {
		effectiveAllowWrite = true
	} else if approvalMode == "read_only" {
		effectiveAllowWrite = false
	}
	noTools := binding != nil && binding.noTools
	prompt := formatNativeSelfPrompt(messages, approvalMode, allowWrite)
	effectiveApproval := approvalMode
	if noTools {
		effectiveAllowWrite = false
		effectiveApproval = "read_only"
		prompt = formatNativeSleepPrompt(messages)
	}
	res, err := runner(ctx, SelfNativeTurnRequest{
		AgentID:      model.AgentID,
		SessionID:    existingSID,
		Workspace:    ws,
		Prompt:       prompt,
		Provider:     agentProv,
		Model:        agentModel,
		Effort:       agentEffort,
		ApprovalMode: effectiveApproval,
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
