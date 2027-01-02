package agentapi

import (
	"context"
	"errors"
	"strings"

	"astrorder.dev/app-server/internal/targetfs"
	"astrorder.dev/app-server/internal/workspacewatch"
)

func (h *Handler) fallbackWatchService() *workspacewatch.Service {
	opts := workspacewatch.Options{Store: h.options.Store}
	if r, ok := h.options.FileResolver.(*targetfs.Resolver); ok {
		opts.Resolver = r
	}
	return workspacewatch.NewService(opts)
}

func (h *Handler) invokeWorkspaceWatchList(ctx context.Context, payload map[string]any) (any, error) {
	if h.options.WatchList != nil {
		return h.options.WatchList(ctx, payload)
	}
	svc := h.fallbackWatchService()
	rules, defaultSK, events, err := svc.List(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":                  true,
		"items":               rules,
		"total":               len(rules),
		"default_session_key": defaultSK,
		"recent_events":       events,
	}, nil
}

func (h *Handler) invokeWorkspaceWatchAdd(ctx context.Context, payload map[string]any) (any, error) {
	if h.options.WatchAdd != nil {
		return h.options.WatchAdd(ctx, payload)
	}
	svc := h.fallbackWatchService()
	return InvokeWorkspaceWatchAdd(ctx, svc, payload)
}

func (h *Handler) invokeWorkspaceWatchRemove(ctx context.Context, payload map[string]any) (any, error) {
	if h.options.WatchRemove != nil {
		return h.options.WatchRemove(ctx, payload)
	}
	svc := h.fallbackWatchService()
	return InvokeWorkspaceWatchRemove(ctx, svc, payload)
}

// InvokeWorkspaceWatchAdd parses an Agent API payload and registers a directory watch rule.
func InvokeWorkspaceWatchAdd(ctx context.Context, svc *workspacewatch.Service, payload map[string]any) (any, error) {
	watchPath := strings.TrimSpace(payloadString(payload, "path"))
	if watchPath == "" {
		watchPath = strings.TrimSpace(payloadString(payload, "dir"))
	}
	if watchPath == "" {
		return nil, NewAgentApiError("invalid_input", "path is required")
	}

	req := workspacewatch.AddRequest{
		Name:             strings.TrimSpace(payloadString(payload, "name")),
		Path:             watchPath,
		ConnectionID:     strings.TrimSpace(payloadString(payload, "connection_id")),
		TargetSessionKey: strings.TrimSpace(payloadString(payload, "target_session_key")),
		ProjectName:      strings.TrimSpace(payloadString(payload, "project_name")),
	}
	if req.ProjectName == "" {
		req.ProjectName = strings.TrimSpace(payloadString(payload, "project"))
	}
	if rawRec, exists := payload["recursive"]; exists && rawRec != nil {
		b, ok := parseLooseBool(rawRec)
		if !ok {
			return nil, NewAgentApiError("invalid_input", "recursive must be a boolean")
		}
		req.Recursive = &b
	}
	if rawEn, exists := payload["enabled"]; exists && rawEn != nil {
		b, ok := parseLooseBool(rawEn)
		if !ok {
			return nil, NewAgentApiError("invalid_input", "enabled must be a boolean")
		}
		req.Enabled = &b
	}
	if rawDeb, exists := payload["debounce_seconds"]; exists && rawDeb != nil {
		n, ok := parseLooseInt(rawDeb)
		if !ok || n <= 0 {
			return nil, NewAgentApiError("invalid_input", "debounce_seconds must be a positive integer")
		}
		req.DebounceSeconds = n
	}
	if rawIg, exists := payload["ignore_patterns"]; exists && rawIg != nil {
		list, err := parseStringListValue(rawIg, "ignore_patterns")
		if err != nil {
			return nil, NewAgentApiError("invalid_input", err.Error())
		}
		req.IgnorePatterns = list
	}

	rule, err := svc.Add(ctx, req)
	if err != nil {
		if errors.Is(err, workspacewatch.ErrWatchPathForbidden) {
			return nil, NewAgentApiError("forbidden", err.Error())
		}
		if errors.Is(err, workspacewatch.ErrWatchPathRequired) || errors.Is(err, workspacewatch.ErrWatchPathInvalid) || strings.Contains(err.Error(), "格式无效") {
			return nil, NewAgentApiError("invalid_input", err.Error())
		}
		return nil, err
	}
	return map[string]any{
		"ok":                  true,
		"item":                rule,
		"default_session_key": svc.DefaultCommandCenterSession(ctx),
	}, nil
}

// InvokeWorkspaceWatchRemove removes a watch rule by id or path.
func InvokeWorkspaceWatchRemove(ctx context.Context, svc *workspacewatch.Service, payload map[string]any) (any, error) {
	idOrPath := strings.TrimSpace(payloadString(payload, "id"))
	if idOrPath == "" {
		idOrPath = strings.TrimSpace(payloadString(payload, "path"))
	}
	if idOrPath == "" {
		return nil, NewAgentApiError("invalid_input", "id or path is required")
	}
	removed, ok, err := svc.Remove(ctx, idOrPath)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, NewAgentApiError("not_found", "watch rule not found")
	}
	return map[string]any{
		"ok":      true,
		"deleted": true,
		"item":    removed,
	}, nil
}
