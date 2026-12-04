package bots

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Invoke resolves a Bot, stages any attached files into <bot.Workspace>/inbox/<job-id>/,
// composes a push-brief prompt with optional caller traceback pointers, and spawns a clean job session.
func (s *Service) Invoke(ctx context.Context, req InvokeRequest) (*InvokeResponse, error) {
	botRef := strings.TrimSpace(req.Bot)
	if botRef == "" {
		return nil, fmt.Errorf("%w: bot 标识不能为空", ErrInvalid)
	}
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" && len(req.AttachmentIDs) > 0 {
		prompt = "请处理随本消息附带的图片/文件附件。"
	}
	if prompt == "" {
		return nil, fmt.Errorf("%w: 任务说明（prompt）不能为空", ErrInvalid)
	}
	bot, err := s.registry.Find(ctx, botRef)
	if err != nil {
		return nil, fmt.Errorf("%w: 未找到 Bot %q", ErrNotFound, botRef)
	}
	if s.options.Spawner == nil {
		return nil, fmt.Errorf("session spawner is not configured")
	}

	jobID := fmt.Sprintf("job-%s-%s", time.Now().UTC().Format("20060102-150405"), randomHex(2))
	var inboxDir string
	var stagedFiles []StagedFile
	if len(req.AttachPaths) > 0 {
		inboxDir, stagedFiles, err = s.StageAttachmentsToInbox(ctx, req.CallerConnectionID, req.CallerWorkspace, *bot, jobID, req.AttachPaths)
		if err != nil {
			return nil, err
		}
	}

	notifyCaller := true
	if bot.DefaultNotifyCaller != nil {
		notifyCaller = *bot.DefaultNotifyCaller
	}
	if req.NotifyCaller != nil {
		notifyCaller = *req.NotifyCaller
	}

	fullPrompt := composeBotBrief(*bot, jobID, prompt, inboxDir, stagedFiles, req.CallerSessionKey, req.CallerWorkspace, req.CallerConnectionID, notifyCaller)

	reqAgentID := strings.TrimSpace(req.AgentID)
	agentID := nonEmpty(reqAgentID, bot.DefaultAgentID)
	var baseProvider, baseModel, baseEffort string
	if cfg, ok := bot.FindAgentConfig(agentID); ok {
		baseProvider = cfg.Provider
		baseModel = cfg.Model
		baseEffort = cfg.Effort
	} else if reqAgentID == "" || reqAgentID == bot.DefaultAgentID {
		baseProvider = bot.DefaultProvider
		baseModel = bot.DefaultModel
		baseEffort = bot.DefaultEffort
	}
	reqProvider := strings.TrimSpace(req.Provider)
	reqModel := strings.TrimSpace(req.Model)
	reqEffort := strings.TrimSpace(req.Effort)

	provider := nonEmpty(reqProvider, baseProvider)
	model := nonEmpty(reqModel, baseModel)
	effort := reqEffort
	if effort == "" && (reqModel == "" || strings.EqualFold(reqModel, baseModel)) {
		effort = baseEffort
	}
	rawApproval := nonEmpty(strings.TrimSpace(req.ApprovalMode), bot.DefaultApprovalMode)
	approvalMode, err := NormalizeApprovalMode(rawApproval)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = fmt.Sprintf("[%s] %s", bot.Name, truncateRunes(firstNonEmptyLine(prompt, jobID), 36))
	}
	opID := strings.TrimSpace(req.OperationID)
	if opID == "" {
		opID = "bot-" + jobID
	}

	spawnRes, err := s.options.Spawner(ctx, SpawnRequest{
		OperationID:  opID,
		AgentID:      agentID,
		Title:        title,
		Workspace:    bot.Workspace,
		Model:        model,
		Provider:     provider,
		Effort:       effort,
		ApprovalMode:  approvalMode,
		Prompt:        fullPrompt,
		AttachmentIDs: req.AttachmentIDs,
		Caller:        req.Caller,
	})
	if err != nil {
		return nil, err
	}

	resp := &InvokeResponse{
		OK:          true,
		Bot:         *bot,
		JobID:       jobID,
		InboxDir:    inboxDir,
		StagedFiles: stagedFiles,
		Session:     spawnRes.Session,
		Receipt:     spawnRes.Receipt,
		OperationID: nonEmpty(spawnRes.OperationID, opID),
		Stage:       spawnRes.Stage,
	}
	return resp, nil
}

func composeBotBrief(
	bot BotProfile,
	jobID string,
	prompt string,
	inboxDir string,
	staged []StagedFile,
	callerSessionKey string,
	callerWorkspace string,
	callerConnectionID string,
	notifyCaller bool,
) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("【Bot 任务派单 · %s | %s】\n\n", bot.Name, jobID))
	b.WriteString(prompt)
	if len(staged) > 0 {
		b.WriteString("\n\n---\n【已推送到本工作区的任务素材】\n")
		b.WriteString(fmt.Sprintf("目录：`%s`\n", inboxDir))
		for _, item := range staged {
			b.WriteString(fmt.Sprintf("- `%s`（%d bytes）\n", item.TargetPath, item.Size))
		}
	}
	trimmedCallerKey := strings.TrimSpace(callerSessionKey)
	trimmedCallerWS := strings.TrimSpace(callerWorkspace)
	if len(bot.SecretBindings) > 0 {
		b.WriteString("\n\n---\n【已授权密钥（零明文安全调用）】\n")
		b.WriteString("以下密钥已在星序密钥管理中安全授权给本专才 Bot，**切勿向用户索要或打印明文密钥**；执行前先调用 `astrorder-agent secrets list` 查看字段占位符与允许访问的域名：\n")
		for _, bind := range bot.SecretBindings {
			modeDesc := "L1 零明文安全代理 / 令牌代换（推荐：`secrets http` / `secrets token` / `secrets gateway-url`）"
			if bind.AllowEnvExec {
				modeDesc = "L1 零明文代理 + L2 受控子进程注入（`secrets exec --alias " + bind.Alias + " -- <cmd>`）"
			}
			b.WriteString(fmt.Sprintf("- 别名 `%s`：%s\n", bind.Alias, modeDesc))
		}
	}
	if trimmedCallerKey != "" || trimmedCallerWS != "" {
		b.WriteString("\n\n---\n【发起方上下文（按需参考，无需默认跨项目翻找）】\n")
		if trimmedCallerKey != "" {
			b.WriteString(fmt.Sprintf("- 发起会话：`%s`\n", trimmedCallerKey))
		}
		if trimmedCallerWS != "" {
			envLabel := nonEmpty(strings.TrimSpace(callerConnectionID), "local")
			b.WriteString(fmt.Sprintf("- 发起工作区：`%s`（环境：`%s`）\n", trimmedCallerWS, envLabel))
		}
		b.WriteString("说明：以上任务描述与 inbox 附件已尽量自包含；如执行中判断确需补充源项目材料或向发起方确认，可按需读取或联系发起会话。\n")
	}
	if trimmedCallerKey != "" && notifyCaller {
		b.WriteString("\n---\n【任务完成自动回告约定】\n")
		b.WriteString("任务完成交付（或遇到需发起方决策的阻塞）后，请主动向发起会话回传交付摘要与最终产物绝对路径：\n")
		b.WriteString(fmt.Sprintf("`astrorder-agent sessions send --session %s --text \"【来自 %s | %s】<交付结论、产物绝对路径与验收摘要>\"`\n", trimmedCallerKey, bot.Name, jobID))
	}
	return b.String()
}
