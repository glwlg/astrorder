package sessions

import (
	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"context"
	"fmt"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"log/slog"
	"strings"
	"sync"
	"time"
)

type keyedLockEntry struct {
	mu   sync.Mutex
	refs int
}

// keyedMutex provides per-key mutual exclusion with reference-counted cleanup
// so transient session/handoff/approval keys are deleted once released.
type keyedMutex struct {
	mu      sync.Mutex
	entries map[string]*keyedLockEntry
}

func newKeyedMutex() *keyedMutex {
	return &keyedMutex{entries: make(map[string]*keyedLockEntry)}
}

func (k *keyedMutex) acquireEntry(key string) *keyedLockEntry {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.entries == nil {
		k.entries = make(map[string]*keyedLockEntry)
	}
	e := k.entries[key]
	if e == nil {
		e = &keyedLockEntry{}
		k.entries[key] = e
	}
	e.refs++
	return e
}

func (k *keyedMutex) releaseEntry(key string, e *keyedLockEntry) {
	k.mu.Lock()
	e.refs--
	if e.refs == 0 && k.entries[key] == e {
		delete(k.entries, key)
	}
	k.mu.Unlock()
}

func (k *keyedMutex) Lock(key string) func() {
	e := k.acquireEntry(key)
	e.mu.Lock()
	var once sync.Once
	return func() {
		once.Do(func() {
			e.mu.Unlock()
			k.releaseEntry(key, e)
		})
	}
}

func (k *keyedMutex) TryLock(key string) (func(), bool) {
	e := k.acquireEntry(key)
	if !e.mu.TryLock() {
		k.releaseEntry(key, e)
		return nil, false
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			e.mu.Unlock()
			k.releaseEntry(key, e)
		})
	}, true
}

func (k *keyedMutex) Len() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.entries)
}

var nativeAttachLocks = newKeyedMutex()

// ReadModel checks the live binding. A missing Hermes binding can be reopened
// from its exact persisted session without resubmitting the previous command.
func (h *Handler) ensureNativeBinding(ctx context.Context, session map[string]any) error {
	return h.ensureNativeBindingWithOptions(ctx, session, nil)
}

func (h *Handler) ensureNativeBindingLazy(ctx context.Context, session map[string]any, extraOpts map[string]any) error {
	opts := map[string]any{"lazy_open": true}
	for k, v := range extraOpts {
		opts[k] = v
	}
	return h.ensureNativeBindingWithOptions(ctx, session, opts)
}

func (h *Handler) ensureNativeBindingForDelete(ctx context.Context, session map[string]any) error {
	err := h.bindNativeSessionWithOptions(ctx, session, map[string]any{"delete_only": true})
	if err != nil {
		slog.Warn("native session delete binding failed", "agent_id", stringValue(session, "agent_id"), "session_id", stringValue(session, "id"), "error", err)
	}
	return err
}

func (h *Handler) ensureNativeBindingWithOptions(ctx context.Context, session map[string]any, extraOpts map[string]any) error {
	err := h.bindNativeSessionWithOptions(ctx, session, extraOpts)
	if err == nil {
		sleepKey := sleepPreferenceKey(stringValue(session, "agent_id"), stringValue(session, "id"))
		if pref, pErr := h.store.GetPreference(ctx, sleepKey); pErr != nil {
			err = pErr
		} else if pref.Exists {
			_, err = h.store.DeletePreference(ctx, sleepKey)
		}
	}
	if err == nil {
		err = h.restoreCodexApproval(ctx, session)
	}
	if err == nil {
		err = h.refreshHermesApprovals(ctx, session)
	}
	if err != nil {
		// The HTTP layer reports only a status code; keep the cause findable.
		slog.Warn("native session binding failed", "agent_id", stringValue(session, "agent_id"), "session_id", stringValue(session, "id"), "error", err)
	}
	return err
}

// ensureNativeBindingForHistory guarantees the native session exists in the daemon for
// read-only history fetches without running approval-mode RPC readback/writes or
// redundant SQLite preference deletes on every GET /messages request.
func (h *Handler) ensureNativeBindingForHistory(ctx context.Context, session map[string]any) error {
	return h.ensureNativeBindingForHistoryWithFallback(ctx, session, false)
}

func (h *Handler) ensureNativeBindingForHistoryWithFallback(ctx context.Context, session map[string]any, fastFailAlreadyLoading bool) error {
	err := h.bindNativeSessionInternal(ctx, session, nil, fastFailAlreadyLoading)
	if err != nil {
		slog.Warn("native session history binding failed", "agent_id", stringValue(session, "agent_id"), "session_id", stringValue(session, "id"), "error", err)
	}
	return err
}

func (h *Handler) bindNativeSession(ctx context.Context, session map[string]any) error {
	return h.bindNativeSessionInternal(ctx, session, nil, false)
}

func (h *Handler) bindNativeSessionWithOptions(ctx context.Context, session map[string]any, extraOpts map[string]any) error {
	return h.bindNativeSessionInternal(ctx, session, extraOpts, false)
}

func (h *Handler) bindNativeSessionInternal(ctx context.Context, session map[string]any, extraOpts map[string]any, fastFailAlreadyLoading bool) error {
	aid, sid := stringValue(session, "agent_id"), stringValue(session, "id")
	agent, err := h.store.GetAgent(ctx, aid)
	if err != nil {
		return err
	}
	kind := stringValue(agent, "kind")
	switch kind {
	case "antigravity-ssh":
		kind = "antigravity"
	case "codex-ssh":
		kind = "codex"
	case "grok-ssh":
		kind = "grok"
	case "ssh":
		kind = "hermes"
	}
	if kind != "hermes" && kind != "codex" && kind != "grok" && kind != "antigravity" {
		return nil
	}
	if h.client == nil || h.client.Runtime == nil {
		return fmt.Errorf("daemon runtime is unavailable")
	}
	if err := h.requireAgentConnection(ctx, agent); err != nil {
		return err
	}
	nativeID := stringValue(session, "source_session_id")
	if nativeID == "" {
		nativeID = sid
	}
	ref := buildSessionRef(aid, nativeID, stringValue(session, "connection_id"))
	_, err = h.client.Runtime.ReadModel(ctx, &pb.ReadModelRequest{Session: ref})
	recoverable := func(err error) bool {
		return status.Code(err) == codes.NotFound || (kind == "hermes" || kind == "codex" || kind == "antigravity") && status.Code(err) == codes.Unavailable
	}
	if !recoverable(err) {
		return err
	}
	key := h.client.DaemonID() + "\x00" + aid + "\x00" + nativeID
	unlock := nativeAttachLocks.Lock(key)
	defer unlock()
	_, err = h.client.Runtime.ReadModel(ctx, &pb.ReadModelRequest{Session: ref})
	if !recoverable(err) {
		return err
	}
	target, err := h.resolveRuntimeTarget(ctx, agent)
	if err != nil {
		return err
	}
	cwd := stringValue(session, "workspace")
	attachReq := &pb.AttachSessionRequest{Session: ref, Target: target, Cwd: optString(cwd)}
	deleteOnly := extraOpts != nil && extraOpts["delete_only"] == true
	var nativeOpts map[string]any
	attachedWithSavedModel := false
	if kind == "antigravity" {
		nativeOpts = map[string]any{}
		current := session
		if fresh, gErr := h.store.GetSession(ctx, aid, sid); gErr == nil && fresh != nil {
			current = fresh
		}
		if !deleteOnly {
			mode := stringValue(current, "selected_approval_mode")
			switch mode {
			case "full_access":
				nativeOpts["permission_mode"] = "always-proceed"
			case "auto":
				nativeOpts["permission_mode"] = "auto"
			case "manual":
				nativeOpts["permission_mode"] = "request-review"
			}
			savedModel := stringValue(current, "selected_model")
			if savedModel != "" && !isAntigravityInternalWorkerModel(savedModel) {
				nativeOpts["model"] = savedModel
				attachedWithSavedModel = true
			}
		}
		for k, v := range extraOpts {
			nativeOpts[k] = v
		}
		if len(nativeOpts) > 0 {
			attachReq.NativeOptions, _ = encodeNativeJSON("antigravity.attach.v1", nativeOpts)
		}
	}
	receipt, err := h.client.Session.AttachSession(ctx, attachReq)
	alreadyAttachedViaReadModel := false
	if err != nil && isSessionAlreadyLoadingError(ctx, err) {
		if fastFailAlreadyLoading {
			if _, rmErr := h.client.Runtime.ReadModel(ctx, &pb.ReadModelRequest{Session: ref}); rmErr == nil {
				alreadyAttachedViaReadModel = true
				err = nil
			}
		} else {
			for attempt, delay := range alreadyLoadingRetryDelays {
				slog.Warn("native session is already being loaded; waiting before retry", "agent_id", aid, "session_id", sid, "attempt", attempt+1, "delay", delay, "error", err)
				timer := time.NewTimer(delay)
				select {
				case <-ctx.Done():
					timer.Stop()
					return ctx.Err()
				case <-timer.C:
				}
				if _, rmErr := h.client.Runtime.ReadModel(ctx, &pb.ReadModelRequest{Session: ref}); rmErr == nil {
					alreadyAttachedViaReadModel = true
					err = nil
					break
				}
				receipt, err = h.client.Session.AttachSession(ctx, attachReq)
				if err == nil || !isSessionAlreadyLoadingError(ctx, err) {
					break
				}
			}
		}
	}
	fallbackModelAttached := false
	if err != nil && kind == "antigravity" && attachedWithSavedModel && !deleteOnly && isStaleModelAttachError(ctx, err) {
		slog.Warn("retrying Antigravity attach without unavailable saved model", "agent_id", aid, "session_id", sid, "saved_model", nativeOpts["model"], "error", err)
		fallbackOpts := map[string]any{}
		for k, v := range nativeOpts {
			if k == "model" {
				continue
			}
			fallbackOpts[k] = v
		}
		fallbackReq := &pb.AttachSessionRequest{
			Session:        attachReq.Session,
			Target:         attachReq.Target,
			Cwd:            attachReq.Cwd,
			RuntimeControl: attachReq.RuntimeControl,
		}
		if len(fallbackOpts) > 0 {
			fallbackReq.NativeOptions, _ = encodeNativeJSON("antigravity.attach.v1", fallbackOpts)
		}
		receipt, err = h.client.Session.AttachSession(ctx, fallbackReq)
		if err == nil {
			fallbackModelAttached = true
		}
	}
	if err != nil && deleteOnly && cwd != "" && (kind == "codex" || kind == "grok") && isDeleteMissingWorkspaceError(ctx, err) {
		slog.Warn("retrying delete attach without missing session workspace", "agent_id", aid, "session_id", sid, "workspace", cwd, "error", err)
		fallbackReq := &pb.AttachSessionRequest{
			Session:        attachReq.Session,
			Target:         attachReq.Target,
			Cwd:            nil,
			RuntimeControl: attachReq.RuntimeControl,
			NativeOptions:  attachReq.NativeOptions,
		}
		receipt, err = h.client.Session.AttachSession(ctx, fallbackReq)
		if err != nil && target.GetSsh() != nil && isDeleteMissingWorkspaceError(ctx, err) {
			rootCwd := "/"
			fallbackReq.Cwd = &rootCwd
			receipt, err = h.client.Session.AttachSession(ctx, fallbackReq)
		}
	}
	if err != nil {
		return err
	}
	if !alreadyAttachedViaReadModel {
		if receipt == nil || !receipt.Attached || receipt.Session == nil || receipt.Session.SessionId != nativeID || receipt.Session.GetAgentId() != aid || receipt.Session.GetConnectionId() != ref.GetConnectionId() {
			return fmt.Errorf("native reattachment identity was not confirmed")
		}
		if receipt.Status != pb.SessionStatus_SESSION_STATUS_IDLE && receipt.Status != pb.SessionStatus_SESSION_STATUS_RUNNING && receipt.Status != pb.SessionStatus_SESSION_STATUS_WAITING_APPROVAL {
			return fmt.Errorf("native reattachment status was not confirmed")
		}
	}
	if deleteOnly {
		return nil
	}
	modelState, err := h.client.Runtime.ReadModel(ctx, &pb.ReadModelRequest{Session: ref})
	if err == nil {
		if stringValue(session, "control_state") == "unbound" {
			_, _ = h.store.UpdateSession(ctx, aid, sid, map[string]any{"control_state": "owned"})
		}
		if kind == "antigravity" && modelState != nil {
			nextModel := strings.TrimSpace(modelState.GetModel())
			savedModel, _ := nativeOpts["model"].(string)
			if nextModel != "" && (fallbackModelAttached || (attachedWithSavedModel && nextModel != savedModel)) {
				nextProvider := strings.TrimSpace(modelState.GetProvider())
				if nextProvider == "" {
					nextProvider = "antigravity"
				}
				_, _ = h.store.SetSessionModelBinding(ctx, aid, sid, nextProvider, nextModel)
				if nextEffort := strings.TrimSpace(modelState.GetEffort()); nextEffort != "" {
					_, _ = h.store.SetSessionReasoningBinding(ctx, aid, sid, nextEffort)
				}
			}
		}
	}
	return err
}

func isStaleModelAttachError(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil {
		return false
	}
	code := status.Code(err)
	if code == codes.Canceled || code == codes.DeadlineExceeded || code == codes.PermissionDenied || code == codes.Unauthenticated {
		return false
	}
	msg := strings.ToLower(strings.TrimSpace(err.Error()))
	for _, needle := range []string{
		"unknown antigravity model",
		"unknown model key",
		"model not found",
		"invalid antigravity model",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func isDeleteMissingWorkspaceError(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil {
		return false
	}
	code := status.Code(err)
	if code == codes.Canceled || code == codes.DeadlineExceeded || code == codes.PermissionDenied || code == codes.Unauthenticated {
		return false
	}
	msg := strings.ToLower(strings.TrimSpace(err.Error()))
	if msg == "eof" {
		return true
	}
	for _, needle := range []string{
		": eof",
		"unexpected eof",
		"workspace is invalid",
		"workspace is outside the allowlist",
		"no such file or directory",
		"cannot find the path",
		"directory name is invalid",
		"not a directory",
		"chdir ",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

var alreadyLoadingRetryDelays = []time.Duration{
	400 * time.Millisecond,
	700 * time.Millisecond,
	1000 * time.Millisecond,
	1400 * time.Millisecond,
	1800 * time.Millisecond,
}

func isSessionAlreadyLoadingError(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil {
		return false
	}
	code := status.Code(err)
	if code == codes.Canceled || code == codes.DeadlineExceeded || code == codes.PermissionDenied || code == codes.Unauthenticated {
		return false
	}
	msg := strings.ToLower(strings.TrimSpace(err.Error()))
	for _, needle := range []string{
		"already being loaded",
		"session is loading",
		"already loading",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}
