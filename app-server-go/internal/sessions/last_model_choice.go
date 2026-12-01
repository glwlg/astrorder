package sessions

import (
	"context"
	"log/slog"
	"strings"

	sessiondv1 "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const agentLastModelPreferencePrefix = "agent_last_model:"

type agentLastModelChoice struct {
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
}

func agentLastModelPreferenceKey(agentID string) string {
	return agentLastModelPreferencePrefix + strings.TrimSpace(agentID)
}

func (h *Handler) getAgentLastModelChoice(ctx context.Context, agentID string) (agentLastModelChoice, bool) {
	aid := strings.TrimSpace(agentID)
	if aid == "" || h.store == nil {
		return agentLastModelChoice{}, false
	}
	pref, err := h.store.GetPreference(ctx, agentLastModelPreferenceKey(aid))
	if err != nil || !pref.Exists || pref.Value == nil {
		return agentLastModelChoice{}, false
	}
	m, ok := pref.Value.(map[string]any)
	if !ok {
		return agentLastModelChoice{}, false
	}
	choice := agentLastModelChoice{
		Provider: strings.TrimSpace(stringValue(m, "provider")),
		Model:    strings.TrimSpace(stringValue(m, "model")),
		Effort:   strings.TrimSpace(stringValue(m, "effort")),
	}
	if isAntigravityInternalWorkerModel(choice.Model) {
		choice.Model = ""
	}
	if choice.Model == "" && choice.Effort == "" {
		return agentLastModelChoice{}, false
	}
	return choice, true
}

func (h *Handler) saveAgentLastModelChoice(ctx context.Context, agentID, provider, model, effort string) {
	aid := strings.TrimSpace(agentID)
	if aid == "" || h.store == nil {
		return
	}
	provider = strings.TrimSpace(provider)
	model = strings.TrimSpace(model)
	effort = strings.TrimSpace(effort)
	if isAntigravityInternalWorkerModel(model) {
		return
	}
	if model == "" && effort == "" {
		return
	}
	choice := agentLastModelChoice{
		Provider: provider,
		Model:    model,
		Effort:   effort,
	}
	if err := h.store.SetPreference(ctx, agentLastModelPreferenceKey(aid), choice, true); err != nil {
		slog.Warn("failed to save remembered agent model choice", "agent_id", aid, "error", err)
	}
}

func (h *Handler) clearAgentLastModelChoice(ctx context.Context, agentID string) {
	aid := strings.TrimSpace(agentID)
	if aid == "" || h.store == nil {
		return
	}
	_, _ = h.store.DeletePreference(ctx, agentLastModelPreferenceKey(aid))
}

func shouldRetryCreateWithoutRememberedChoice(ctx context.Context, receipt *sessiondv1.CommandReceipt, err error) bool {
	if ctx.Err() != nil {
		return false
	}
	if err != nil {
		switch status.Code(err) {
		case codes.Unavailable, codes.DeadlineExceeded, codes.Canceled:
			return false
		default:
			return true
		}
	}
	return confirmedReceipt(receipt) != nil
}

// applyRememberedEffortIfNeeded ensures runtimes whose native session creation
// ignores effort (such as Codex thread/start) still apply the user's remembered
// reasoning effort right after creation, without ever failing session creation.
func (h *Handler) applyRememberedEffortIfNeeded(
	ctx context.Context,
	agentID, sessionID, connID, kind, model, effort string,
) bool {
	effort = strings.TrimSpace(effort)
	if effort == "" || h.client == nil || h.client.Runtime == nil {
		return false
	}
	isAntigravity := kind == "antigravity" || kind == "antigravity-ssh"
	if isAntigravity && model != "" && antigravityEffortFromModel(model) != "" {
		return true
	}
	ref := buildSessionRef(agentID, sessionID, connID)
	state, readErr := h.client.Runtime.ReadModel(ctx, &sessiondv1.ReadModelRequest{Session: ref})
	if readErr != nil || state == nil {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(state.GetEffort()), effort) {
		return true
	}
	receipt, setErr := h.client.Runtime.SetReasoning(ctx, &sessiondv1.SetReasoningRequest{
		Meta:    newCommandMeta("", ""),
		Session: ref,
		Effort:  effort,
	})
	if setErr != nil || confirmedReceipt(receipt) != nil {
		slog.Warn("remembered reasoning effort was not accepted on newly created session",
			"agent_id", agentID,
			"session_id", sessionID,
			"effort", effort,
			"error", setErr,
		)
		return false
	}
	return true
}
