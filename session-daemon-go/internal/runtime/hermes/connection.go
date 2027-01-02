package hermes

import (
	core "astrorder.dev/session-daemon/internal/runtime"
	"context"
	"errors"
	"fmt"
	"time"
)

func runtimeControl(r core.Request) bool {
	params, _ := r.Fields["params"].(map[string]any)
	return params["runtime_control"] == true
}

func (a *Adapter) connectControl(ctx context.Context, r core.Request) (core.Result, error) {
	if r.SessionID == "" {
		return core.Result{}, fmt.Errorf("control identity is required")
	}
	if err := a.startProcess(ctx); err != nil {
		return core.Result{}, err
	}
	profile := a.config.ProfileName
	if profile == "" {
		profile = "default"
	}
	source := a.config.SourceID
	if source == "" {
		source = "hermes-local-" + profile
	}
	metadata := map[string]any{"agent_id": a.config.AgentID, "runtime_id": a.config.AgentID, "source_id": source, "profile_name": profile, "runtime_control": true}
	name := a.config.AgentName
	if name == "" {
		name = "Hermes"
	}
	metadata["name"] = name
	if a.config.ConnectionID != "" {
		metadata["connection_id"] = a.config.ConnectionID
	}
	a.mu.Lock()
	if a.closed || a.failed {
		a.mu.Unlock()
		return core.Result{}, fmt.Errorf("Hermes transport unavailable")
	}
	a.sessions[r.SessionID] = &SessionState{SessionID: r.SessionID, Status: "idle", Metadata: metadata}
	a.mu.Unlock()
	if err := a.publishLocalOwner(r.SessionID, "idle"); err != nil {
		return core.Result{}, err
	}
	if a.config.Emit != nil {
		agent := map[string]any{"id": a.config.AgentID, "kind": "hermes", "name": "Hermes", "status": "ready", "capabilities": []string{"chat", "events", "attachments", "approvals", "stop"}, "control_state": "owned"}
		for k, v := range metadata {
			if k != "agent_id" && k != "runtime_control" {
				agent[k] = v
			}
		}
		if err := a.config.Emit(r.SessionID, "connector.hello", agent, ""); err != nil {
			return core.Result{}, err
		}
	}
	return core.Result{SessionID: r.SessionID, Status: "idle", Payload: metadata}, nil
}

// Query exposes read-only native discovery without acquiring a conversation handle.
func (a *Adapter) Query(ctx context.Context, r core.Request) (map[string]any, error) {
	method, _ := r.Fields["method"].(string)
	switch method {
	case "session.list", "session.active_list", "projects.tree", "projects.project_sessions", "session.history", "models.list", "commands.list":
	default:
		return nil, fmt.Errorf("Hermes runtime query method is not allowed")
	}
	if err := a.startProcess(ctx); err != nil {
		return nil, err
	}
	params, _ := r.Fields["request_params"].(map[string]any)
	if params == nil {
		params = map[string]any{}
	}
	result, err := a.rpc(ctx, method, params)
	if err != nil {
		return nil, err
	}
	return map[string]any{"result": result}, nil
}

func (a *Adapter) isUnavailable() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.failed || a.closed
}

func (a *Adapter) isControlWorker(sessionID string) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	s := a.sessions[sessionID]
	return s != nil && s.Metadata != nil && s.Metadata["runtime_control"] == true
}

func (p *Isolated) findControlWorkerLocked() (string, *Adapter) {
	for id, w := range p.workers {
		if w != nil && w.isControlWorker(id) {
			return id, w
		}
	}
	return "", nil
}

func (p *Isolated) healControlWorker(ctx context.Context, controlID string, dead *Adapter) (*Adapter, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p.mu.Lock()
		if p.closed || p.disconnecting {
			p.mu.Unlock()
			return nil, fmt.Errorf("Hermes control connection is not ready")
		}
		if cur := p.workers[controlID]; cur != dead {
			p.mu.Unlock()
			if cur == nil {
				return nil, fmt.Errorf("Hermes control connection is not ready")
			}
			return cur, nil
		}
		if waitCh := p.controlHealCh; waitCh != nil {
			p.mu.Unlock()
			select {
			case <-waitCh:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if p.attaching[controlID] || p.deleting[controlID] {
			p.mu.Unlock()
			return nil, fmt.Errorf("Hermes control connection is busy")
		}
		healCh := make(chan struct{})
		p.controlHealCh = healCh
		p.attaching[controlID] = true
		p.mu.Unlock()

		releaseHeal := func() {
			p.mu.Lock()
			if p.controlHealCh == healCh {
				p.controlHealCh = nil
			}
			delete(p.attaching, controlID)
			p.mu.Unlock()
			close(healCh)
		}
		defer releaseHeal()

		if closeErr := dead.Close(); closeErr != nil {
			return nil, fmt.Errorf("failed to retire failed Hermes control worker: %w", closeErr)
		}
		dead.mu.RLock()
		eventDone := dead.eventDone
		dead.mu.RUnlock()
		if eventDone != nil {
			timer := time.NewTimer(2 * time.Second)
			select {
			case <-eventDone:
				timer.Stop()
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
				return nil, fmt.Errorf("Hermes failed control projection did not exit")
			}
		}

		replacement := New(p.config)
		p.mu.Lock()
		if p.closed || p.disconnecting {
			p.mu.Unlock()
			_ = replacement.Close()
			return nil, fmt.Errorf("Hermes pool is closed")
		}
		p.starting[replacement] = true
		p.mu.Unlock()

		spawnReq := core.Request{
			SessionID: controlID,
			Fields: map[string]any{
				"params": map[string]any{"runtime_control": true},
			},
		}
		_, err := replacement.Spawn(ctx, spawnReq)
		if err != nil {
			p.mu.Lock()
			delete(p.starting, replacement)
			p.mu.Unlock()
			return nil, errors.Join(err, replacement.Close())
		}

		p.mu.Lock()
		delete(p.starting, replacement)
		if p.closed || p.disconnecting || p.workers[controlID] != dead {
			p.mu.Unlock()
			return nil, errors.Join(fmt.Errorf("Hermes control ownership changed during recovery"), replacement.Close())
		}
		p.workers[controlID] = replacement
		p.mu.Unlock()
		return replacement, nil
	}
}

func (p *Isolated) Query(ctx context.Context, r core.Request) (map[string]any, error) {
	p.mu.Lock()
	controlID, control := p.findControlWorkerLocked()
	closed := p.closed || p.disconnecting
	p.mu.Unlock()
	if closed || control == nil {
		return nil, fmt.Errorf("Hermes control connection is not ready")
	}
	if control.isUnavailable() {
		healed, err := p.healControlWorker(ctx, controlID, control)
		if err != nil {
			return nil, err
		}
		return healed.Query(ctx, r)
	}
	res, err := control.Query(ctx, r)
	if err != nil && ctx.Err() == nil && control.isUnavailable() {
		healed, healErr := p.healControlWorker(ctx, controlID, control)
		if healErr != nil {
			return nil, err
		}
		return healed.Query(ctx, r)
	}
	return res, err
}
