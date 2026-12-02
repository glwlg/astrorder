package agentapi

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"astrorder.dev/app-server/internal/secrets"
)

// SecretBroker defines the broker callbacks exposed by internal/secrets to Agent API.
type SecretBroker interface {
	ListAuthorizedForCaller(ctx context.Context, caller secrets.CallerContext) ([]secrets.AuthorizedSecretSummary, error)
	ProxyHTTP(ctx context.Context, caller secrets.CallerContext, req secrets.HTTPProxyRequest) (*secrets.HTTPProxyResponse, error)
	ExchangeToken(ctx context.Context, caller secrets.CallerContext, req secrets.TokenRequest) (*secrets.TokenResponse, error)
	IssueGatewayURL(ctx context.Context, caller secrets.CallerContext, req secrets.GatewayRequest) (*secrets.GatewayResponse, error)
	IssueExecLease(ctx context.Context, caller secrets.CallerContext, alias string, commandHint string) (*secrets.ExecLeaseResponse, error)
}

// SetSecretBroker wires the Secrets Vault & Broker service onto an initialized Handler.
func (h *Handler) SetSecretBroker(broker SecretBroker) {
	if h == nil {
		return
	}
	h.options.SecretBroker = broker
}

func (h *Handler) resolveSecretCaller(ctx context.Context, payload map[string]any) (secrets.CallerContext, error) {
	callerAID, _ := payload["caller_agent_id"].(string)
	callerSID, _ := payload["caller_session_id"].(string)
	callerConn, _ := payload["caller_connection_id"].(string)
	caller := secrets.CallerContext{
		AgentID:      strings.TrimSpace(callerAID),
		SessionID:    strings.TrimSpace(callerSID),
		ConnectionID: strings.TrimSpace(callerConn),
	}
	if caller.AgentID != "" && caller.SessionID != "" && h.options.Store != nil {
		if sess, err := h.options.Store.GetSession(ctx, caller.AgentID, caller.SessionID); err == nil && sess != nil {
			if ws, ok := sess["workspace"].(string); ok {
				caller.Workspace = strings.TrimSpace(ws)
			}
			if root, ok := sess["worktree_root_workspace"].(string); ok {
				caller.WorktreeRoot = strings.TrimSpace(root)
			}
			if cid, ok := sess["connection_id"].(string); ok && strings.TrimSpace(cid) != "" {
				caller.ConnectionID = strings.TrimSpace(cid)
			}
		}
	}
	return caller, nil
}

func mapSecretError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, secrets.ErrForbidden):
		return NewAgentApiError("forbidden", err.Error())
	case errors.Is(err, secrets.ErrNotFound):
		return NewAgentApiError("not_found", err.Error())
	case errors.Is(err, secrets.ErrInvalid):
		return NewAgentApiError("invalid_input", err.Error())
	default:
		return NewAgentApiError("secret_error", err.Error())
	}
}

func (h *Handler) invokeSecretsList(ctx context.Context, payload map[string]any) (any, error) {
	if h.options.SecretBroker == nil {
		return map[string]any{"items": []any{}}, nil
	}
	caller, err := h.resolveSecretCaller(ctx, payload)
	if err != nil {
		return nil, err
	}
	items, err := h.options.SecretBroker.ListAuthorizedForCaller(ctx, caller)
	if err != nil {
		return nil, mapSecretError(err)
	}
	if items == nil {
		items = []secrets.AuthorizedSecretSummary{}
	}
	return map[string]any{"items": items}, nil
}

func (h *Handler) invokeSecretsToken(ctx context.Context, payload map[string]any) (any, error) {
	if h.options.SecretBroker == nil {
		return nil, NewAgentApiError("unavailable", "Secrets service is not configured")
	}
	caller, err := h.resolveSecretCaller(ctx, payload)
	if err != nil {
		return nil, err
	}
	req := secrets.TokenRequest{}
	req.Alias, _ = payload["alias"].(string)
	req.ForceRefresh, _ = payload["force_refresh"].(bool)
	res, err := h.options.SecretBroker.ExchangeToken(ctx, caller, req)
	if err != nil {
		return nil, mapSecretError(err)
	}
	return res, nil
}

func (h *Handler) invokeSecretsHTTP(ctx context.Context, payload map[string]any) (any, error) {
	if h.options.SecretBroker == nil {
		return nil, NewAgentApiError("unavailable", "Secrets service is not configured")
	}
	caller, err := h.resolveSecretCaller(ctx, payload)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, NewAgentApiError("invalid_input", "failed to encode secrets.http payload")
	}
	var req secrets.HTTPProxyRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", "invalid secrets.http payload: "+err.Error())
	}
	res, err := h.options.SecretBroker.ProxyHTTP(ctx, caller, req)
	if err != nil {
		return nil, mapSecretError(err)
	}
	return res, nil
}

func (h *Handler) invokeSecretsGateway(ctx context.Context, payload map[string]any) (any, error) {
	if h.options.SecretBroker == nil {
		return nil, NewAgentApiError("unavailable", "Secrets service is not configured")
	}
	caller, err := h.resolveSecretCaller(ctx, payload)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, NewAgentApiError("invalid_input", "failed to encode secrets.gateway payload")
	}
	var req secrets.GatewayRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, NewAgentApiError("invalid_input", "invalid secrets.gateway payload: "+err.Error())
	}
	res, err := h.options.SecretBroker.IssueGatewayURL(ctx, caller, req)
	if err != nil {
		return nil, mapSecretError(err)
	}
	return res, nil
}

func (h *Handler) invokeSecretsExecLease(ctx context.Context, payload map[string]any) (any, error) {
	if h.options.SecretBroker == nil {
		return nil, NewAgentApiError("unavailable", "Secrets service is not configured")
	}
	caller, err := h.resolveSecretCaller(ctx, payload)
	if err != nil {
		return nil, err
	}
	alias, _ := payload["alias"].(string)
	cmdHint, _ := payload["command"].(string)
	res, err := h.options.SecretBroker.IssueExecLease(ctx, caller, alias, cmdHint)
	if err != nil {
		return nil, mapSecretError(err)
	}
	return res, nil
}
