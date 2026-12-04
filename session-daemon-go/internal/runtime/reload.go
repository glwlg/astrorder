package runtime

import (
	"context"
	"errors"
	"fmt"
)

var ErrRuntimeBusy = errors.New("runtime activity is not confirmed idle")

type ConfigReloader interface{ ReloadConfig(context.Context) error }

// reserveLocked gates starts/commands against per-runtime maintenance. Metadata
// locks are never held while the native reload callback performs IO.
func (r *Registry) reserveLocked(kind string) error {
	return r.reserveConnLocked(kind, "")
}

func (r *Registry) reserveConnLocked(kind, connectionID string) error {
	if r.draining || r.isReloadingLocked(kind, connectionID) {
		return ErrRuntimeBusy
	}
	r.inflight++
	r.operations[kind]++
	if connectionID != "" {
		r.connOperations[connScopeKey(kind, connectionID)]++
	} else {
		r.unscopedOperations[kind]++
	}
	return nil
}

func (r *Registry) releaseConnLocked(kind, connectionID string) {
	r.inflight--
	r.operations[kind]--
	if connectionID != "" {
		key := connScopeKey(kind, connectionID)
		r.connOperations[key]--
		if r.connOperations[key] <= 0 {
			delete(r.connOperations, key)
		}
	} else {
		r.unscopedOperations[kind]--
		if r.unscopedOperations[kind] <= 0 {
			delete(r.unscopedOperations, kind)
		}
	}
	r.notifyOpDoneLocked()
}

func (r *Registry) release(kind string) {
	r.mu.Lock()
	r.releaseConnLocked(kind, "")
	r.mu.Unlock()
}
func (r *Registry) BusyFor(kind string) bool {
	r.mu.RLock()
	busy := r.operations[kind] > 0 || r.reloading[kind] || r.hasAnyConnReloadingLocked(kind)
	owners := map[string]bool{}
	for id, owner := range r.owners {
		if owner == kind {
			owners[id] = true
		}
	}
	r.mu.RUnlock()
	if busy {
		return true
	}
	states := r.Sessions()
	for id := range owners {
		state, ok := states[id]
		if !ok || state.Status != "idle" {
			return true
		}
	}
	return false
}
func (r *Registry) ReloadConfig(ctx context.Context, kind string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	slot := r.slots[kind]
	var adapter Adapter
	if slot != nil {
		adapter = slot.adapter
	}
	reloader, ok := adapter.(ConfigReloader)
	if !ok {
		r.mu.Unlock()
		return fmt.Errorf("runtime %q has no native config reloader", kind)
	}
	if r.draining || r.operations[kind] > 0 || r.reloading[kind] || r.hasAnyConnReloadingLocked(kind) {
		r.mu.Unlock()
		return ErrRuntimeBusy
	}
	r.reloading[kind] = true
	r.inflight++
	slot.inflight++
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.reloading, kind)
		r.inflight--
		slot.inflight--
		toClose := r.takeDrainableRetiredLocked(slot)
		r.mu.Unlock()
		if toClose != nil {
			_ = closeSlot(toClose)
		}
	}()
	// The lease prevents new native work between snapshot and reload.
	r.mu.RLock()
	owned := map[string]Result{}
	for id, owner := range r.owners {
		if owner == kind && r.slotForSessionLocked(id, owner) == slot {
			owned[id] = r.states[id]
		}
	}
	r.mu.RUnlock()
	if snapshotter, ok := adapter.(Snapshotter); ok {
		snapshot := snapshotter.Snapshot()
		for id := range owned {
			current, found := snapshot[id]
			if !found || current.SessionID != id {
				return ErrRuntimeBusy
			}
			owned[id] = current
		}
	}
	for _, state := range owned {
		if state.Status != "idle" {
			return ErrRuntimeBusy
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return reloader.ReloadConfig(ctx)
}
