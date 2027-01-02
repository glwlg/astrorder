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

func (h *Handler) resolveSecretCaller(ctx context.Context, payload map[string]any) (secrets.CallerContext, map[string]any, error) {
	verifiedCaller, verifiedSession := verifiedCallerFromContext(ctx)
	if verifiedCaller == nil || verifiedSession == nil {
		return secrets.CallerContext{}, nil, NewAgentApiError("invalid_caller", "secrets capabilities require a validated caller session")
	}

	sessAgentID, _ := verifiedSession["agent_id"].(string)
	if sessAgentID != verifiedCaller.AgentID {
		return secrets.CallerContext{}, nil, NewAgentApiError("forbidden", "caller session ownership mismatch")
	}

	connID := verifiedCaller.ConnectionID
	if cid, ok := verifiedSession["connection_id"].(string); ok && strings.TrimSpace(cid) != "" {
		connID = NormalizeConnectionID(cid)
	}

	workspace, _ := verifiedSession["workspace"].(string)
	workspace = strings.TrimSpace(workspace)
	if workspace == "" {
		return secrets.CallerContext{}, nil, NewAgentApiError("forbidden", "verified caller session has no bound workspace")
	}

	worktreeRoot, _ := verifiedSession["worktree_root_workspace"].(string)
	worktreeRoot = strings.TrimSpace(worktreeRoot)

	// Reject any attempt to override verified workspace/connection in payload.
	if rawWS, exists := payload["workspace"]; exists && rawWS != nil {
		if wsOverride, ok := rawWS.(string); ok && strings.TrimSpace(wsOverride) != "" && !sameNormalizedWorkspace(wsOverride, workspace) {
			return secrets.CallerContext{}, nil, NewAgentApiError("forbidden", "workspace override conflicts with verified caller session")
		}
	}
	if rawConn, exists := payload["connection_id"]; exists && rawConn != nil {
		if connOverride, ok := rawConn.(string); ok && strings.TrimSpace(connOverride) != "" && NormalizeConnectionID(connOverride) != connID {
			return secrets.CallerContext{}, nil, NewAgentApiError("forbidden", "connection_id override conflicts with verified caller session")
		}
	}

	caller := secrets.CallerContext{
		AgentID:      verifiedCaller.AgentID,
		SessionID:    verifiedCaller.SessionID,
		ConnectionID: connID,
		Workspace:    workspace,
		WorktreeRoot: worktreeRoot,
	}
	return caller, verifiedSession, nil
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
	caller, _, err := h.resolveSecretCaller(ctx, payload)
	if err != nil {
		return nil, err
	}
	if h.options.SecretBroker == nil {
		return map[string]any{"items": []any{}}, nil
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
	caller, _, err := h.resolveSecretCaller(ctx, payload)
	if err != nil {
		return nil, err
	}
	if h.options.SecretBroker == nil {
		return nil, NewAgentApiError("unavailable", "Secrets service is not configured")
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
	caller, _, err := h.resolveSecretCaller(ctx, payload)
	if err != nil {
		return nil, err
	}
	if h.options.SecretBroker == nil {
		return nil, NewAgentApiError("unavailable", "Secrets service is not configured")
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
	caller, _, err := h.resolveSecretCaller(ctx, payload)
	if err != nil {
		return nil, err
	}
	if h.options.SecretBroker == nil {
		return nil, NewAgentApiError("unavailable", "Secrets service is not configured")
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
	caller, sess, err := h.resolveSecretCaller(ctx, payload)
	if err != nil {
		return nil, err
	}
	if archivedAt, _ := sess["archived_at"].(string); strings.TrimSpace(archivedAt) != "" {
		return nil, NewAgentApiError("forbidden", "archived sessions cannot request secrets.exec_lease")
	}
	if ctrlState, _ := sess["control_state"].(string); strings.EqualFold(strings.TrimSpace(ctrlState), "external") {
		return nil, NewAgentApiError("forbidden", "external unowned sessions cannot request secrets.exec_lease")
	}
	if h.options.SecretBroker == nil {
		return nil, NewAgentApiError("unavailable", "Secrets service is not configured")
	}
	alias, _ := payload["alias"].(string)
	if strings.TrimSpace(alias) == "" {
		return nil, NewAgentApiError("invalid_input", "alias is required for secrets.exec_lease")
	}
	cmdHint, _ := payload["command"].(string)
	res, err := h.options.SecretBroker.IssueExecLease(ctx, caller, alias, cmdHint)
	if err != nil {
		return nil, mapSecretError(err)
	}
	return res, nil
}
