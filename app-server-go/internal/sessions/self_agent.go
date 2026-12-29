package sessions

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/store"
	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
)

// SelfAgentTurnRequest describes one private digital twin turn executed by a
// user-selected native Agent (Codex / Antigravity / Hermes / Grok) inside the
// dedicated noosphere-self workspace.
type SelfAgentTurnRequest struct {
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

// SelfAgentTurnResult reports the assistant text and persistent native session
// identity after a completed private twin turn.
type SelfAgentTurnResult struct {
	SessionID string
	Content   string
	Model     string
	Created   bool
}

// RunSelfAgentTurn executes one turn inside a persistent private native Agent
// session rooted strictly in a managed noosphere-self directory.
// The session is marked ephemeral=true and native_kind='noosphere_self' so it
// never leaks into public session lists, search, notifications, or EventHub.
func (h *Handler) RunSelfAgentTurn(ctx context.Context, req SelfAgentTurnRequest) (SelfAgentTurnResult, error) {
	aid := strings.TrimSpace(req.AgentID)
	ws := strings.TrimSpace(req.Workspace)
	prompt := strings.TrimSpace(req.Prompt)
	if aid == "" || ws == "" || prompt == "" {
		return SelfAgentTurnResult{}, errors.New("心室原生 Agent 参数不完整")
	}
	if !store.IsPrivateNoosphereSelfWorkspace(ws) {
		return SelfAgentTurnResult{}, errors.New("心室原生 Agent 只能在受管 noosphere-self 目录运行")
	}
	if h.store == nil || h.client == nil || h.client.Session == nil || h.client.Runtime == nil || h.client.Events == nil {
		return SelfAgentTurnResult{}, errors.New("会话后台服务暂不可用")
	}
	agent, err := h.store.GetAgent(ctx, aid)
	if err != nil {
		return SelfAgentTurnResult{}, err
	}
	if agent == nil {
		return SelfAgentTurnResult{}, fmt.Errorf("未找到已接入的原生 Agent：%s", aid)
	}
	kind := canonicalAgentKind(stringValue(agent, "kind"))
	switch kind {
	case "codex", "antigravity", "hermes", "grok":
	default:
		return SelfAgentTurnResult{}, fmt.Errorf("暂不支持该原生 Agent 类型作为心室引擎：%s", kind)
	}
	conn := stringValue(agent, "connection_id")
	target, err := h.resolveRuntimeTarget(ctx, agent)
	if err != nil {
		return SelfAgentTurnResult{}, err
	}

	var ref *pb.SessionRef
	createdNew := false
	baseline := map[string]bool{}

	// 1. Try to reuse existing persistent private session (never adopt a public session).
	if sid := strings.TrimSpace(req.SessionID); sid != "" {
		existing, gErr := h.store.GetSession(ctx, aid, sid)
		if gErr == nil && (existing == nil || store.IsPrivateNoosphereSelfSession(existing)) {
			candidate := buildSessionRef(aid, sid, conn)
			receipt, aErr := h.client.Session.AttachSession(ctx, &pb.AttachSessionRequest{
				Session: candidate,
				Target:  target,
				Cwd:     optString(ws),
			})
			if aErr == nil && receipt != nil && receipt.Attached && receipt.Session != nil {
				ref = receipt.Session
				if items, _, pErr := h.handoffHistoryPage(ctx, agent, kind, ref, 30, nil); pErr == nil {
					for _, item := range items {
						if id := stringValue(item, "id"); id != "" {
							baseline[id] = true
						}
					}
				}
			}
		}
	}

	effectivePerm := strings.ToLower(strings.TrimSpace(req.ApprovalMode))
	switch effectivePerm {
	case "read_only", "auto", "full_access":
	default:
		if req.AllowWrite {
			effectivePerm = "auto"
		} else {
			effectivePerm = "read_only"
		}
	}
	runtimeApprovalMode := "auto"
	if effectivePerm == "full_access" || (kind == "antigravity" && effectivePerm == "auto") {
		// Headless private twin turns have no interactive approval UI. Antigravity
		// only auto-approves session/request_permission when mode == "full_access"
		// (analogous to Codex approvalPolicy == "never" in auto mode).
		runtimeApprovalMode = "full_access"
	}

	// 2. Create a fresh persistent private native session confined to noosphere-self/.
	if ref == nil {
		created, cErr := h.createSelfNativeSession(ctx, target, kind, ws, strings.TrimSpace(req.Provider), strings.TrimSpace(req.Model), strings.TrimSpace(req.Effort), effectivePerm)
		if cErr != nil {
			return SelfAgentTurnResult{}, fmt.Errorf("创建心室原生会话失败：%w", cErr)
		}
		ref = created.Session
		createdNew = true
	}

	sid := ref.GetSessionId()
	if (createdNew || kind == "antigravity") && h.client.Runtime != nil {
		appCtx, stopApp := context.WithTimeout(ctx, 10*time.Second)
		_, _ = h.client.Runtime.SetApprovalMode(appCtx, &pb.SetApprovalModeRequest{
			Meta:    newCommandMeta("", ""),
			Session: ref,
			Mode:    runtimeApprovalMode,
		})
		stopApp()
	}
	// Persist private marker in SQLite WITHOUT publishing to public EventHub.
	_, err = h.store.UpsertSession(ctx, map[string]any{
		"id":                     sid,
		"source_session_id":      sid,
		"agent_id":               aid,
		"title":                  "[识海心室]",
		"workspace":              ws,
		"connection_id":          agent["connection_id"],
		"status":                 "idle",
		"ephemeral":              true,
		"native_kind":            store.PrivateNoosphereSelfKind,
		"selected_approval_mode": runtimeApprovalMode,
		"history_state":          "available",
		"control_state":          "owned",
		"updated_at":             time.Now().UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		return SelfAgentTurnResult{}, err
	}

	sendID := randomCompletionOpID()
	policy := &pb.SendPolicy{
		NativeOptions: &pb.NativeJson{
			Schema:   "astrorder." + kind + ".send.options.v1",
			Utf8Json: []byte(`{"idle_only":true}`),
		},
	}
	if kind == "codex" {
		policy.ApprovalPolicy = optString("never")
	}

	send, err := h.client.Session.Send(ctx, &pb.SendRequest{
		Meta:    newCommandMeta(sendID, sendID),
		Session: ref,
		Input:   []*pb.InputPart{{Part: &pb.InputPart_Text{Text: &pb.TextInput{Text: prompt}}}},
		Policy:  policy,
	})
	if err != nil {
		return SelfAgentTurnResult{}, fmt.Errorf("发送至心室原生 Agent 失败：%w", err)
	}
	turnID := send.GetTurnId()
	if err := confirmedReceipt(send); err != nil || !send.GetAccepted() {
		return SelfAgentTurnResult{}, fmt.Errorf("心室原生 Agent 未确认执行请求：%v", err)
	}

	autoApproveHeadless := func(approvalID string) {
		if h.client == nil || h.client.Session == nil {
			return
		}
		decision := pb.ApprovalDecision_APPROVAL_DECISION_ACCEPT
		if effectivePerm == "read_only" {
			decision = pb.ApprovalDecision_APPROVAL_DECISION_DECLINE
		}
		rCtx, stopR := context.WithTimeout(ctx, 5*time.Second)
		defer stopR()
		_, _ = h.client.Session.RespondApproval(rCtx, &pb.RespondApprovalRequest{
			Meta:       newCommandMeta("", ""),
			Session:    ref,
			ApprovalId: &pb.ExactIdentifier{Value: &pb.ExactIdentifier_Text{Text: approvalID}},
			Decision:   decision,
		})
	}
	_, replyText, err := h.waitHandoffSummaryWithApproval(ctx, agent, ref, baseline, send, sendID, autoApproveHeadless)
	if err != nil {
		if ctx.Err() != nil {
			intCtx, stopInt := context.WithTimeout(context.Background(), 5*time.Second)
			_, _ = h.client.Session.Interrupt(intCtx, &pb.InterruptRequest{
				Meta:    newCommandMeta("", ""),
				Session: ref,
				TurnId:  optString(turnID),
			})
			stopInt()
		}
		return SelfAgentTurnResult{}, fmt.Errorf("等待心室原生 Agent 回复失败：%w", err)
	}

	name := stringValue(agent, "name")
	if name == "" {
		name = aid
	}
	return SelfAgentTurnResult{
		SessionID: sid,
		Content:   strings.TrimSpace(replyText),
		Model:     fmt.Sprintf("原生 Agent · %s", name),
		Created:   createdNew,
	}, nil
}

// CloseSelfAgentSession tears down a retired private native session (on rotate,
// refresh, or engine switch) without emitting public session events.
func (h *Handler) CloseSelfAgentSession(ctx context.Context, agentID, sessionID string) error {
	aid := strings.TrimSpace(agentID)
	sid := strings.TrimSpace(sessionID)
	if aid == "" || sid == "" || h.store == nil {
		return nil
	}
	row, err := h.store.GetSession(ctx, aid, sid)
	if err != nil {
		return err
	}
	// Never close/delete a non-private user session.
	if row != nil && !store.IsPrivateNoosphereSelfSession(row) {
		return nil
	}
	conn := ""
	if row != nil {
		conn = stringValue(row, "connection_id")
	} else if agent, aErr := h.store.GetAgent(ctx, aid); aErr == nil && agent != nil {
		conn = stringValue(agent, "connection_id")
	}
	if h.client != nil && h.client.Session != nil {
		ref := buildSessionRef(aid, sid, conn)
		delCtx, stopDel := context.WithTimeout(ctx, 10*time.Second)
		receipt, dErr := h.client.Session.DeleteSession(delCtx, &pb.DeleteSessionRequest{
			Meta:    newCommandMeta("", ""),
			Session: ref,
		})
		stopDel()
		if dErr != nil || confirmedReceipt(receipt) != nil {
			closeCtx, stopClose := context.WithTimeout(ctx, 8*time.Second)
			_, _ = h.client.Session.CloseSession(closeCtx, &pb.CloseSessionRequest{
				Meta:    newCommandMeta("", ""),
				Session: ref,
			})
			stopClose()
		}
	}
	_, _ = h.store.DeleteSession(ctx, aid, sid)
	return nil
}

func (h *Handler) createSelfNativeSession(ctx context.Context, target *pb.RuntimeTarget, kind, workspace, provider, model, effort, approvalMode string) (*pb.CommandReceipt, error) {
	req := &pb.CreateSessionRequest{Meta: newCommandMeta("", ""), Target: target}
	switch kind {
	case "codex":
		sandbox := "read-only"
		switch approvalMode {
		case "full_access":
			sandbox = "danger-full-access"
		case "auto":
			sandbox = "workspace-write"
		}
		native, _ := encodeNativeJSON("codex.create.v1", map[string]any{
			"title":          "[识海心室]",
			"ephemeral":      false,
			"approvalPolicy": "never",
			"sandbox":        sandbox,
		})
		req.Options = &pb.CreateSessionRequest_Codex{
			Codex: &pb.CodexCreateOptions{
				Cwd:           workspace,
				Provider:      optString(provider),
				Model:         optString(model),
				Effort:        optString(effort),
				NativeOptions: native,
			},
		}
	case "hermes":
		native, _ := encodeNativeJSON("hermes.create.v1", map[string]any{
			"cwd":       workspace,
			"title":     "[识海心室]",
			"ephemeral": false,
		})
		req.Options = &pb.CreateSessionRequest_Hermes{
			Hermes: &pb.HermesCreateOptions{
				Provider:      optString(provider),
				Model:         optString(model),
				Effort:        optString(effort),
				NativeOptions: native,
			},
		}
	case "antigravity":
		agyEffort := effort
		if model != "" {
			agyEffort = ""
		}
		req.Options = &pb.CreateSessionRequest_Antigravity{
			Antigravity: &pb.AntigravityCreateOptions{
				Cwd:    workspace,
				Model:  optString(model),
				Effort: optString(agyEffort),
			},
		}
	case "grok":
		req.Options = &pb.CreateSessionRequest_Grok{
			Grok: &pb.GrokCreateOptions{
				Cwd:    workspace,
				Model:  optString(model),
				Effort: optString(effort),
			},
		}
	default:
		return nil, fmt.Errorf("unsupported native agent kind: %s", kind)
	}
	receipt, err := h.client.Session.CreateSession(ctx, req)
	if err != nil {
		return nil, err
	}
	if err := confirmedReceipt(receipt); err != nil {
		return nil, err
	}
	if receipt.Session == nil || receipt.Session.SessionId == "" || receipt.Session.GetAgentId() != target.GetAgentId() || receipt.Session.GetConnectionId() != target.GetConnectionId() {
		return nil, errors.New("心室原生会话归属校验失败")
	}
	return receipt, nil
}

func (h *Handler) isPrivateSelfSession(ctx context.Context, agentID, sessionID string) bool {
	if h.store == nil || strings.TrimSpace(sessionID) == "" {
		return false
	}
	var row map[string]any
	var err error
	if strings.TrimSpace(agentID) != "" {
		row, err = h.store.GetSession(ctx, strings.TrimSpace(agentID), strings.TrimSpace(sessionID))
	} else {
		row, err = h.store.FindSessionByID(ctx, strings.TrimSpace(sessionID))
	}
	return err == nil && store.IsPrivateNoosphereSelfSession(row)
}
