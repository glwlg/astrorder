// Package antigravity hosts the official agy acp (Agent Client Protocol)
// JSON-RPC stdio transport. Conversation bodies remain in Antigravity's own
// SQLite store; live streaming events, dynamic model/mode/thought controls,
// and interactive permission requests run over official ACP.
package antigravity

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	core "astrorder.dev/session-daemon/internal/runtime"
)

type Config struct {
	Executable             string
	Arguments, Environment []string
	Workspace              string
	Allowed                []string
	AgentID                string
	AgentName              string
	ConnectionID           string
	Home                   string
	Emit                   func(string, string, map[string]any, string) error
}

type Adapter struct {
	mu                    sync.Mutex
	acpMu                 sync.Mutex
	drainingMu            sync.Mutex
	config                Config
	client                *acpClient
	drainingClients       map[*acpClient]struct{}
	perSessionUnsupported bool
	sessions              map[string]*session
	earlyUpdates          map[string]*earlyUpdateBucket
	opening               map[string]bool
	openingFlights        map[string]*openSessionFlight
	closed                bool
	catalog               map[string]string
	sshStarter            SSHStarter
	remoteHelper          RemoteHelperFunc
	quotaMu               sync.Mutex
	tierInfo              map[string]any
	quotaCache            map[string]any
	quotaCachedAt         time.Time
	quotaFailedAt         time.Time
	quotaInFlight         chan struct{}
	modelsMu              sync.Mutex
	modelsCache           []map[string]any
	modelsCachedAt        time.Time
	usageCacheMu           sync.Mutex
	usageCache             map[string]cachedConvEntry
	binaryProbeMu          sync.Mutex
	binaryProbeVal         string
	binaryProbeAt          time.Time
	binaryProbeUnsupported bool
}

type openSessionFlight struct {
	done   chan struct{}
	cancel context.CancelFunc
	res    core.Result
	err    error
}

var (
	antigravityResumeFlightTimeout      = 90 * time.Second
	antigravityAlreadyLoadingRetryDelay = 350 * time.Millisecond
)

func isAntigravityAlreadyLoadingError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(strings.TrimSpace(err.Error()))
	return strings.Contains(msg, "already being loaded") ||
		strings.Contains(msg, "session is loading") ||
		strings.Contains(msg, "already loading")
}

type session struct {
	mu                 sync.Mutex
	id, cwd, status    string
	model, effort      string
	mode, command      string
	control, closed    bool
	closing            bool
	readonly           bool
	deleteOnly         bool
	deletePending      bool
	staleBinary        bool
	rotating           bool
	promptRunning      bool
	activePrompts      int
	promptSeq          uint64
	askReleaseSeq      uint64
	askReleasing       bool
	promptWaitCh       chan struct{}
	inFlightCommands   map[uint64]string
	reactiveWaiting    bool
	reactiveMonitorGen uint64
	cancelRequested    bool
	cancelAt           time.Time
	lastUpdateAt       time.Time
	suppressReplay     bool
	client             *acpClient
	models             []map[string]any
	thoughtLevels      []string
	availableCommands  []map[string]any
	approvals          map[string]*pendingApproval
	toolItems          map[string]*acpToolState
	liveSeq            int
	activeMsgID        string
	activeText         strings.Builder
	activeThinking     strings.Builder
	lastUsedTokens     int64
	contextWindow      int64
	hasCumMetrics      bool
	cumInputTokens     int64
	cumOutputTokens    int64
	cumCachedTokens    int64
	cumReasonTokens    int64
	cumTotalTokens     int64
	isResumed          bool
	unclaimedDetached  bool // protected by Adapter.mu: detached openSessionFlight completed after all callers canceled
	lastUsageSync      time.Time

	eventCh   chan func()
	eventStop chan struct{}
	eventDone chan struct{}
	stopOnce  sync.Once
}

func newSession(id, cwd string, c *acpClient) *session {
	s := &session{
		id:               id,
		cwd:              cwd,
		status:           "idle",
		mode:             "manual",
		client:           c,
		inFlightCommands: make(map[uint64]string),
		approvals:        make(map[string]*pendingApproval),
		toolItems:        make(map[string]*acpToolState),
		eventCh:          make(chan func(), 512),
		eventStop:        make(chan struct{}),
		eventDone:        make(chan struct{}),
	}
	go s.runEventWorker()
	return s
}

func (s *session) runEventWorker() {
	defer close(s.eventDone)
	for {
		select {
		case fn := <-s.eventCh:
			if fn != nil {
				fn()
			}
		case <-s.eventStop:
			for {
				select {
				case fn := <-s.eventCh:
					if fn != nil {
						fn()
					}
				default:
					return
				}
			}
		}
	}
}

func (s *session) enqueue(fn func()) {
	if s == nil || s.eventCh == nil {
		fn()
		return
	}
	select {
	case <-s.eventStop:
		return
	default:
	}
	select {
	case s.eventCh <- fn:
	case <-s.eventStop:
	}
}

func (s *session) stopWorker() {
	if s == nil || s.eventStop == nil {
		return
	}
	s.stopOnce.Do(func() {
		close(s.eventStop)
	})
}

func (s *session) nextLiveIDLocked() string {
	s.liveSeq++
	return fmt.Sprintf("antigravity:%s:live:%d", s.id, s.liveSeq)
}

func (s *session) hasTransport() bool {
	return s.client != nil
}

func (s *session) transportExited() bool {
	if s.control || s.readonly || s.deleteOnly {
		return false
	}
	if s.client == nil {
		return false
	}
	return s.client.exited()
}

func (s *session) remoteExitConfirmed() bool {
	if s.client == nil {
		return true
	}
	return s.client.remoteExitConfirmed()
}

func New(c Config) *Adapter {
	if c.AgentID == "" {
		if c.ConnectionID != "" {
			c.AgentID = fmt.Sprintf("ssh-antigravity-%s", c.ConnectionID)
		} else {
			c.AgentID = "local-antigravity"
		}
	}
	if c.Home == "" && c.ConnectionID == "" {
		c.Home, _ = os.UserHomeDir()
	}
	return &Adapter{
		config:         c,
		sessions:       map[string]*session{},
		earlyUpdates:   map[string]*earlyUpdateBucket{},
		opening:        map[string]bool{},
		openingFlights: map[string]*openSessionFlight{},
		catalog:        map[string]string{},
	}
}

func (a *Adapter) agentName() string {
	if a.config.AgentName != "" {
		return a.config.AgentName
	}
	return "Antigravity"
}

func (a *Adapter) probeSessionID() string {
	if a.config.ConnectionID != "" {
		return "probe-antigravity-" + a.config.ConnectionID
	}
	return "probe-antigravity-local"
}

func isWindowsHostPath(raw string) bool {
	if len(raw) >= 2 && ((raw[0] >= 'a' && raw[0] <= 'z') || (raw[0] >= 'A' && raw[0] <= 'Z')) && raw[1] == ':' {
		return true
	}
	return strings.HasPrefix(raw, `\\`)
}

func str(m map[string]any, k string) string {
	if m == nil {
		return ""
	}
	v, _ := m[k].(string)
	return v
}

func options(r core.Request) map[string]any {
	p, _ := r.Fields["params"].(map[string]any)
	if p == nil {
		if r.Fields == nil {
			return map[string]any{}
		}
		return r.Fields
	}
	out := map[string]any{}
	for k, v := range p {
		out[k] = v
	}
	for k, v := range r.Fields {
		if k != "params" {
			out[k] = v
		}
	}
	return out
}

func (a *Adapter) allowedRemote(clean string) bool {
	for _, root := range a.config.Allowed {
		if !strings.HasPrefix(root, "/") {
			continue
		}
		cleanRoot := path.Clean(root)
		if cleanRoot == "/" || clean == cleanRoot || strings.HasPrefix(clean, cleanRoot+"/") {
			return true
		}
	}
	return false
}

func (a *Adapter) workspace(raw string) (string, error) {
	if a.sshStarter != nil || a.config.ConnectionID != "" {
		if strings.ContainsRune(raw, 0) {
			return "", fmt.Errorf("remote Antigravity workspace contains null byte")
		}
		if raw == "" || isWindowsHostPath(raw) {
			if strings.HasPrefix(a.config.Workspace, "/") {
				raw = a.config.Workspace
			} else {
				raw = "/"
			}
		}
		if !strings.HasPrefix(raw, "/") {
			return "", fmt.Errorf("remote Antigravity workspace must be an absolute POSIX path")
		}
		clean := path.Clean(raw)
		if !a.allowedRemote(clean) {
			return "", fmt.Errorf("Antigravity workspace is outside allowlist")
		}
		return clean, nil
	}
	if raw == "" {
		raw = a.config.Workspace
	}
	p, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	p, err = filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(p)
	if err != nil || !st.IsDir() {
		return "", fmt.Errorf("Antigravity workspace must be an existing directory")
	}
	for _, root := range a.config.Allowed {
		root, err = filepath.EvalSymlinks(root)
		if err != nil {
			continue
		}
		rel, e := filepath.Rel(root, p)
		if e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel) {
			return p, nil
		}
	}
	return "", fmt.Errorf("Antigravity workspace is outside allowlist")
}

func isInternalWorkerModel(model string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(model)), "-worker")
}

func (a *Adapter) result(s *session) core.Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := "owned"
	if s.readonly {
		state = "readonly"
	}
	payload := map[string]any{
		"session_id":        s.id,
		"source_session_id": s.id,
		"agent_id":          a.config.AgentID,
		"source_id":         a.config.AgentID,
		"runtime_id":        a.config.AgentID,
		"name":              a.agentName(),
		"runtime_control":   s.control,
		"control_state":     state,
		"workspace":         s.cwd,
		"model":             s.model,
		"effort":            s.effort,
	}
	if a.config.ConnectionID != "" {
		payload["connection_id"] = a.config.ConnectionID
	}
	return core.Result{SessionID: s.id, Status: s.status, Payload: payload}
}

func (a *Adapter) emit(id, kind string, p map[string]any, status string) error {
	if a.config.Emit == nil {
		return nil
	}
	return a.config.Emit(id, kind, p, status)
}

func (a *Adapter) event(s *session, kind string, data map[string]any, status string) error {
	return a.emit(s.id, "connector.event", map[string]any{
		"agent_id":   a.config.AgentID,
		"session_id": s.id,
		"type":       kind,
		"data":       data,
	}, status)
}

func (a *Adapter) announce(s *session) error {
	if s.control || s.deleteOnly {
		return nil
	}
	s.mu.Lock()
	model, effort, status, readonly := s.model, s.effort, s.status, s.readonly
	cwd := s.cwd
	s.mu.Unlock()
	ctrlState := "owned"
	if readonly {
		ctrlState = "readonly"
	}
	data := map[string]any{
		"history_state":     "available",
		"native_kind":       "rpc",
		"model":             model,
		"effort":            effort,
		"provider":          "antigravity",
		"control_state":     ctrlState,
		"id":                s.id,
		"agent_id":          a.config.AgentID,
		"source_id":         a.config.AgentID,
		"source_session_id": s.id,
		"workspace":         cwd,
		"status":            status,
		"updated_at":        time.Now().UTC().Format(time.RFC3339Nano),
	}
	if a.config.ConnectionID != "" {
		data["connection_id"] = a.config.ConnectionID
	}
	return a.event(s, "session.upsert", data, status)
}

func (a *Adapter) emitOwner(s *session, status, errReason string) error {
	s.mu.Lock()
	c := s.client
	id := s.id
	s.mu.Unlock()
	if c == nil || id == "" {
		return nil
	}
	pid := c.pid()
	if pid <= 0 && c.ssh == nil {
		return nil
	}
	ownerPayload := map[string]any{
		"agent_id":      a.config.AgentID,
		"session_id":    id,
		"runtime_owned": true,
		"status":        status,
	}
	if pid > 0 {
		ownerPayload["owner_pid"] = pid
	}
	if errReason != "" {
		ownerPayload["error"] = errReason
	}
	if a.config.ConnectionID != "" {
		ownerPayload["connection_id"] = a.config.ConnectionID
	}
	return a.emit(id, "runtime.owner", ownerPayload, status)
}

func parseACPAvailableModels(raw any, thoughtLevels []string) []map[string]any {
	modelsMap, _ := raw.(map[string]any)
	if modelsMap == nil {
		return nil
	}
	avail, _ := modelsMap["availableModels"].([]any)
	if len(avail) == 0 {
		return nil
	}
	items := make([]map[string]any, 0, len(avail))
	for _, elem := range avail {
		m, ok := elem.(map[string]any)
		if !ok {
			continue
		}
		id := firstNonEmptyStr(m, "modelId", "id", "model")
		if id == "" {
			continue
		}
		label := firstNonEmptyStr(m, "name", "label", "displayName")
		if label == "" {
			label = id
		}
		efforts := []string{}
		if len(thoughtLevels) > 0 && modelSupportsThoughtLevel(id, label) {
			efforts = append(efforts, thoughtLevels...)
		}
		items = append(items, map[string]any{
			"id":       id,
			"model":    id,
			"name":     label,
			"label":    label,
			"provider": "antigravity",
			"efforts":  efforts,
		})
	}
	return items
}

func modelSupportsThoughtLevel(id, label string) bool {
	lowerID := strings.ToLower(id)
	lowerLabel := strings.ToLower(label)
	for _, suffix := range []string{"-low", "-medium", "-high", "-xhigh", "-max"} {
		if strings.HasSuffix(lowerID, suffix) {
			return true
		}
	}
	return strings.Contains(lowerID, "thinking") || strings.Contains(lowerLabel, "thinking")
}

func (s *session) applyConfigOptionsLocked(opts []any) {
	foundThought := false
	baseModel := ""
	for _, elem := range opts {
		m, ok := elem.(map[string]any)
		if !ok {
			continue
		}
		switch str(m, "id") {
		case "model":
			baseModel = strings.TrimSpace(str(m, "currentValue"))
		case "mode":
			if curMode := strings.TrimSpace(str(m, "currentValue")); curMode != "" {
				if !(s.mode == "full_access" && curMode == "auto") {
					if mapped := fromACPMode(curMode); mapped != "" {
						s.mode = mapped
					}
				}
			}
		case "thought_level":
			foundThought = true
			s.effort = strings.TrimSpace(str(m, "currentValue"))
			levels := []string{}
			if optList, ok := m["options"].([]any); ok {
				for _, optRaw := range optList {
					if optMap, ok := optRaw.(map[string]any); ok {
						if val := strings.TrimSpace(str(optMap, "value")); val != "" {
							levels = append(levels, val)
						}
					}
				}
			}
			s.thoughtLevels = levels
		}
	}
	if !foundThought {
		s.thoughtLevels = nil
		s.effort = ""
	}
	if baseModel != "" && s.effort != "" {
		cand := baseModel + "-" + s.effort
		for _, m := range s.models {
			if str(m, "id") == cand {
				s.model = cand
				break
			}
		}
	}
}

func (a *Adapter) ingestSessionResponse(s *session, resp map[string]any) {
	s.mu.Lock()
	if modelsObj, ok := resp["models"].(map[string]any); ok {
		if cur := strings.TrimSpace(str(modelsObj, "currentModelId")); cur != "" {
			s.model = cur
		}
	}
	if modesObj, ok := resp["modes"].(map[string]any); ok {
		if curMode := strings.TrimSpace(str(modesObj, "currentModeId")); curMode != "" {
			if mapped := fromACPMode(curMode); mapped != "" {
				s.mode = mapped
			}
		}
	}
	if cfgOpts, ok := resp["configOptions"].([]any); ok {
		s.applyConfigOptionsLocked(cfgOpts)
	}
	parsedModels := parseACPAvailableModels(resp["models"], s.thoughtLevels)
	if len(parsedModels) > 0 {
		s.models = parsedModels
	}
	// Re-apply config options once s.models is populated so baseModel+effort resolves cleanly.
	if cfgOpts, ok := resp["configOptions"].([]any); ok {
		s.applyConfigOptionsLocked(cfgOpts)
	}
	s.mu.Unlock()

	if len(parsedModels) > 0 {
		a.modelsMu.Lock()
		a.modelsCache = cloneModelsSlice(parsedModels)
		a.modelsCachedAt = time.Now()
		a.modelsMu.Unlock()
	}

	if metaObj, ok := resp["_meta"].(map[string]any); ok {
		if agyMeta, ok := metaObj["antigravity"].(map[string]any); ok {
			if tierObj, ok := agyMeta["tier"].(map[string]any); ok && len(tierObj) > 0 {
				a.setTierInfo(tierObj)
			}
		}
	}
}

func (a *Adapter) Create(ctx context.Context, r core.Request) (core.Result, error) {
	p := options(r)
	if str(p, "parent_session_id") != "" {
		return core.Result{}, core.RejectBeforeDispatch("Antigravity ACP does not support native conversation fork")
	}
	return a.openSession(ctx, "", p, nil)
}

func (a *Adapter) Spawn(ctx context.Context, r core.Request) (core.Result, error) {
	p := options(r)
	if rc, _ := p["runtime_control"].(bool); rc {
		if r.SessionID == "" {
			return core.Result{}, fmt.Errorf("control identity required")
		}
		if _, err := a.ensureClient(ctx); err != nil {
			return core.Result{}, err
		}
		cwd := a.config.Workspace
		if validated, err := a.workspace(cwd); err == nil {
			cwd = validated
		}
		s := &session{id: r.SessionID, cwd: cwd, status: "idle", control: true}
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.closed {
			return core.Result{}, fmt.Errorf("Antigravity adapter closed")
		}
		if old := a.sessions[s.id]; old != nil {
			return a.result(old), nil
		}
		a.sessions[s.id] = s
		return a.result(s), nil
	}

	if !validID(r.SessionID) {
		return core.Result{}, fmt.Errorf("invalid Antigravity conversation ID")
	}
	a.mu.Lock()
	previous := a.sessions[r.SessionID]
	if previous != nil && !previous.deleteOnly && !previous.transportExited() && previous.unclaimedDetached {
		previous.mu.Lock()
		canAdopt := !previous.closed && previous.status != "error"
		previous.mu.Unlock()
		if canAdopt {
			previous.unclaimedDetached = false
			res := a.result(previous)
			a.mu.Unlock()
			return res, nil
		}
	}
	a.mu.Unlock()

	if delOnly, _ := p["delete_only"].(bool); delOnly {
		if previous != nil && !previous.deleteOnly && !previous.transportExited() {
			return a.result(previous), nil
		}
		cwd := a.config.Workspace
		if validated, wErr := a.workspace(str(p, "cwd")); wErr == nil {
			cwd = validated
		}
		s := &session{id: r.SessionID, cwd: cwd, status: "idle", deleteOnly: true}
		a.mu.Lock()
		if a.closed {
			a.mu.Unlock()
			return core.Result{}, fmt.Errorf("Antigravity adapter closed")
		}
		if cur := a.sessions[r.SessionID]; cur != nil && cur != previous {
			a.mu.Unlock()
			return a.result(cur), nil
		}
		a.sessions[s.id] = s
		a.mu.Unlock()
		return a.result(s), nil
	}

	if previous != nil && !previous.deleteOnly && !previous.transportExited() {
		return core.Result{}, fmt.Errorf("Antigravity transport has not exited; recovery is unsafe")
	}

	// If a detached resume flight for this exact conversation is already in progress
	// (e.g. an earlier caller timed out at 15s while agy acp was still loading a large
	// conversation), join that flight directly instead of issuing a second session/resume
	// that would collide with "Session <id> is already being loaded".
	a.mu.Lock()
	existingFlight := a.openingFlights[r.SessionID]
	a.mu.Unlock()
	if existingFlight != nil {
		select {
		case <-existingFlight.done:
			if existingFlight.err == nil {
				a.mu.Lock()
				if cur := a.sessions[r.SessionID]; cur != nil {
					cur.unclaimedDetached = false
				}
				a.mu.Unlock()
			}
			return existingFlight.res, existingFlight.err
		case <-ctx.Done():
			return core.Result{}, ctx.Err()
		}
	}

	exitedOwner := previous != nil && !previous.deleteOnly && previous.remoteExitConfirmed()
	desktopReadonly, err := a.inspectResumeTarget(ctx, r.SessionID, exitedOwner)
	if desktopReadonly {
		cwd := a.config.Workspace
		if validated, wErr := a.workspace(str(p, "cwd")); wErr == nil {
			cwd = validated
		}
		s := &session{id: r.SessionID, cwd: cwd, status: "idle", readonly: true}
		a.mu.Lock()
		if a.closed || (a.sessions[s.id] != nil && a.sessions[s.id] != previous) {
			a.mu.Unlock()
			return core.Result{}, fmt.Errorf("Antigravity attach unavailable")
		}
		a.sessions[s.id] = s
		a.mu.Unlock()
		return a.result(s), nil
	}
	if err != nil {
		return core.Result{}, err
	}

	return a.openSession(ctx, r.SessionID, p, previous)
}

func (a *Adapter) openSession(ctx context.Context, id string, p map[string]any, previous *session) (core.Result, error) {
	if err := ctx.Err(); err != nil {
		return core.Result{}, err
	}
	cwd, err := a.workspace(str(p, "cwd"))
	if err != nil && id != "" && a.sshStarter == nil && str(p, "cwd") != "" && errors.Is(wUnwrap(err), os.ErrNotExist) {
		cwd, err = a.workspace("")
	}
	if err != nil {
		return core.Result{}, err
	}

	reqModel := strings.TrimSpace(str(p, "model"))
	if id != "" && isInternalWorkerModel(reqModel) {
		reqModel = ""
	}
	reqEffort := strings.TrimSpace(str(p, "effort"))
	reqMode, err := parseRequestedApprovalMode(p)
	if err != nil {
		return core.Result{}, err
	}

	if id == "" {
		openKey := fmt.Sprintf("create-%d", time.Now().UnixNano())
		a.mu.Lock()
		if a.closed || a.opening[openKey] {
			a.mu.Unlock()
			return core.Result{}, fmt.Errorf("Antigravity attach unavailable")
		}
		a.opening[openKey] = true
		a.mu.Unlock()
		defer func() {
			a.mu.Lock()
			delete(a.opening, openKey)
			a.mu.Unlock()
		}()
		return a.runOpenSession(ctx, "", cwd, reqModel, reqEffort, reqMode, nil)
	}

	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return core.Result{}, fmt.Errorf("Antigravity attach unavailable")
	}
	if existing := a.openingFlights[id]; existing != nil {
		a.mu.Unlock()
		select {
		case <-existing.done:
			if existing.err == nil {
				a.mu.Lock()
				if cur := a.sessions[id]; cur != nil {
					cur.unclaimedDetached = false
				}
				a.mu.Unlock()
			}
			return existing.res, existing.err
		case <-ctx.Done():
			return core.Result{}, ctx.Err()
		}
	}
	if a.opening[id] {
		a.mu.Unlock()
		return core.Result{}, fmt.Errorf("Antigravity attach unavailable")
	}
	if a.sessions[id] != previous {
		if cur := a.sessions[id]; previous == nil && cur != nil && !cur.deleteOnly && !cur.transportExited() {
			res := a.result(cur)
			a.mu.Unlock()
			return res, nil
		}
		a.mu.Unlock()
		return core.Result{}, fmt.Errorf("Antigravity conversation already attached")
	}
	flightTimeout := antigravityResumeFlightTimeout
	if flightTimeout <= 0 {
		flightTimeout = 90 * time.Second
	}
	flightCtx, cancel := context.WithTimeout(context.Background(), flightTimeout)
	flight := &openSessionFlight{
		done:   make(chan struct{}),
		cancel: cancel,
	}
	if a.openingFlights == nil {
		a.openingFlights = map[string]*openSessionFlight{}
	}
	a.opening[id] = true
	a.openingFlights[id] = flight
	a.mu.Unlock()

	go func() {
		defer cancel()
		res, openErr := a.runOpenSession(flightCtx, id, cwd, reqModel, reqEffort, reqMode, previous)
		a.mu.Lock()
		flight.res = res
		flight.err = openErr
		if openErr == nil {
			if cur := a.sessions[id]; cur != nil && !cur.deleteOnly && !cur.transportExited() {
				cur.unclaimedDetached = true
			}
		}
		delete(a.opening, id)
		if a.openingFlights[id] == flight {
			delete(a.openingFlights, id)
		}
		close(flight.done)
		a.mu.Unlock()
	}()

	select {
	case <-flight.done:
		if flight.err == nil {
			a.mu.Lock()
			if cur := a.sessions[id]; cur != nil {
				cur.unclaimedDetached = false
			}
			a.mu.Unlock()
		}
		return flight.res, flight.err
	case <-ctx.Done():
		return core.Result{}, ctx.Err()
	}
}

func (a *Adapter) runOpenSession(ctx context.Context, id, cwd, reqModel, reqEffort, reqMode string, previous *session) (core.Result, error) {
	c, err := a.ensureClient(ctx)
	if err != nil {
		return core.Result{}, err
	}
	if a.isClientBinaryStale(ctx, c) {
		if freshClient, rotErr := a.rotateStaleClient(ctx, c); rotErr == nil && freshClient != nil {
			c = freshClient
		}
	}

	openOnClient := func(targetClient *acpClient) (*session, map[string]any, error) {
		var openResp map[string]any
		var openErr error
		var candidate *session
		if id == "" {
			openResp, openErr = targetClient.call(ctx, "session/new", map[string]any{
				"cwd":        cwd,
				"mcpServers": []any{},
			})
			if openErr != nil {
				return nil, nil, openErr
			}
			sid := str(openResp, "sessionId")
			if !validID(sid) {
				return nil, nil, fmt.Errorf("Antigravity ACP did not confirm a valid session ID")
			}
			candidate = newSession(sid, cwd, targetClient)
			return candidate, openResp, nil
		}

		candidate = newSession(id, cwd, targetClient)
		candidate.isResumed = true
		if targetClient.hasResume || !targetClient.hasLoad {
			openResp, openErr = targetClient.call(ctx, "session/resume", map[string]any{
				"sessionId":  id,
				"cwd":        cwd,
				"mcpServers": []any{},
			})
			if openErr != nil && ctx.Err() == nil && !isStaleWorkerBinaryError(openErr) && !isAntigravityAlreadyLoadingError(openErr) {
				if fbCwd, fbErr := a.workspace(""); fbErr == nil && fbCwd != cwd {
					if fbResp, retryErr := targetClient.call(ctx, "session/resume", map[string]any{
						"sessionId":  id,
						"cwd":        fbCwd,
						"mcpServers": []any{},
					}); retryErr == nil {
						cwd = fbCwd
						candidate.cwd = fbCwd
						openResp = fbResp
						openErr = nil
					}
				}
			}
		} else {
			candidate.mu.Lock()
			candidate.suppressReplay = true
			candidate.mu.Unlock()
			a.mu.Lock()
			a.sessions[id] = candidate
			a.mu.Unlock()
			openResp, openErr = targetClient.call(ctx, "session/load", map[string]any{
				"sessionId":  id,
				"cwd":        cwd,
				"mcpServers": []any{},
			})
			candidate.mu.Lock()
			candidate.suppressReplay = false
			candidate.mu.Unlock()
		}
		if openErr != nil {
			candidate.stopWorker()
			a.mu.Lock()
			if a.sessions[id] == candidate {
				if previous != nil {
					a.sessions[id] = previous
				} else {
					delete(a.sessions, id)
				}
			}
			a.mu.Unlock()
			return nil, nil, openErr
		}
		if confirmedID := str(openResp, "sessionId"); confirmedID != "" && confirmedID != id {
			candidate.stopWorker()
			a.mu.Lock()
			if a.sessions[id] == candidate {
				if previous != nil {
					a.sessions[id] = previous
				} else {
					delete(a.sessions, id)
				}
			}
			a.mu.Unlock()
			return nil, nil, fmt.Errorf("Antigravity ACP resumed mismatched session ID")
		}
		return candidate, openResp, nil
	}

	sess, resp, err := openOnClient(c)
	if err != nil && ctx.Err() == nil && c.perSession && isStaleWorkerBinaryError(err) {
		if freshClient, rotErr := a.rotateStaleClient(ctx, c); rotErr == nil && freshClient != nil {
			c = freshClient
			sess, resp, err = openOnClient(c)
		}
	}
	if err != nil && id != "" && ctx.Err() == nil && isAntigravityAlreadyLoadingError(err) {
		// Recovery stage 1: ask the current router to release any orphaned loading
		// slot for this conversation ID without disturbing sibling sessions.
		if c.hasClose && !c.exited() {
			closeCtx, closeCancel := context.WithTimeout(ctx, 2*time.Second)
			_, _ = c.call(closeCtx, "session/close", map[string]any{"sessionId": id})
			closeCancel()
		}
		if delay := antigravityAlreadyLoadingRetryDelay; delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
			case <-timer.C:
			}
		}
		if ctx.Err() == nil {
			sess, resp, err = openOnClient(c)
		}
		// Recovery stage 2: if the router still permanently refuses this conversation
		// with "already being loaded", retire it into drainingClients (preserving all
		// other live sessions on it) and resume this conversation on a fresh router.
		if err != nil && ctx.Err() == nil && isAntigravityAlreadyLoadingError(err) {
			if freshClient, rotErr := a.rotateStaleClient(ctx, c); rotErr == nil && freshClient != nil && freshClient != c {
				c = freshClient
				sess, resp, err = openOnClient(c)
			}
		}
	}
	if err != nil {
		return core.Result{}, mapRPCErrorToPreDispatch(err)
	}
	a.ingestSessionResponse(sess, resp)

	cleanupNew := func() {
		sess.stopWorker()
		if c.hasClose {
			cCtx, cCancel := context.WithTimeout(context.Background(), 2*time.Second)
			_, _ = c.call(cCtx, "session/close", map[string]any{"sessionId": sess.id})
			cCancel()
		}
	}

	fellBackModel := false
	if reqModel != "" {
		if err := a.applyModelOnOpen(ctx, sess, c, reqModel); err != nil {
			if id != "" && isUnavailableAntigravityModelError(err) {
				// Resuming an existing session after an account switch or model catalog
				// change must not fail just because the persisted model is unavailable
				// on the active account; keep the account's current/default model.
				fellBackModel = true
			} else {
				cleanupNew()
				return core.Result{}, err
			}
		}
	}
	if reqEffort != "" && !fellBackModel {
		if err := a.applyEffortOnOpen(ctx, sess, c, reqEffort); err != nil {
			if id == "" {
				cleanupNew()
				return core.Result{}, err
			}
		}
	}
	if reqMode != "" {
		if err := a.applyModeOnOpen(ctx, sess, c, reqMode); err != nil {
			cleanupNew()
			return core.Result{}, err
		}
	}

	if id == "" || fellBackModel {
		sess.mu.Lock()
		emptyModel := sess.model == ""
		sess.mu.Unlock()
		if emptyModel {
			if defModel := a.resolveDefaultModel(ctx); defModel != "" {
				sess.mu.Lock()
				if sess.model == "" {
					sess.model = defModel
				}
				sess.mu.Unlock()
			}
		}
	}

	a.mu.Lock()
	if a.closed || (id != "" && a.sessions[sess.id] != previous && a.sessions[sess.id] != sess) || (id == "" && a.sessions[sess.id] != nil) {
		delete(a.earlyUpdates, sess.id)
		a.mu.Unlock()
		cleanupNew()
		return core.Result{}, fmt.Errorf("Antigravity identity already owned or adapter closed")
	}
	a.sessions[sess.id] = sess
	var early []map[string]any
	if bucket := a.earlyUpdates[sess.id]; bucket != nil {
		early = bucket.updates
	}
	delete(a.earlyUpdates, sess.id)
	a.mu.Unlock()

	for _, upd := range early {
		a.handleSessionUpdate(sess, upd)
	}

	if previous != nil && previous != sess {
		previous.stopWorker()
	}

	if id != "" {
		go func(target *session) {
			uCtx, uCancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer uCancel()
			a.emitSessionUsageSnapshot(uCtx, target)
		}(sess)
	}

	_ = a.emitOwner(sess, "idle", "")
	if err := a.announce(sess); err != nil {
		a.mu.Lock()
		if a.sessions[sess.id] == sess {
			if previous != nil && previous != sess {
				a.sessions[sess.id] = previous
			} else {
				delete(a.sessions, sess.id)
			}
		}
		a.mu.Unlock()
		cleanupNew()
		return core.Result{}, err
	}
	return a.result(sess), nil
}

// rotateIdleSession transparently moves an idle already-attached session off a stale
// agy binary (after an on-disk agy upgrade or a `.old` tool exec error) onto a fresh
// agy ACP client without losing conversation history or disturbing other active turns.
func (a *Adapter) rotateIdleSession(ctx context.Context, s *session, stale *acpClient) error {
	if s == nil || stale == nil {
		return nil
	}
	s.mu.Lock()
	if s.closed || s.deletePending || s.rotating || s.client != stale ||
		s.status != "idle" || s.promptRunning || s.activePrompts > 0 || s.hasPendingAskQuestionLocked() {
		s.mu.Unlock()
		return nil
	}
	s.rotating = true
	sid := s.id
	cwd := s.cwd
	prevModel := s.model
	prevEffort := s.effort
	prevMode := s.mode
	s.mu.Unlock()

	cleared := false
	defer func() {
		if !cleared {
			s.mu.Lock()
			s.rotating = false
			s.mu.Unlock()
		}
	}()

	if stale.hasClose && !stale.exited() {
		closeCtx, closeCancel := context.WithTimeout(ctx, 2*time.Second)
		_, _ = stale.call(closeCtx, "session/close", map[string]any{"sessionId": sid})
		closeCancel()
	}

	freshClient, err := a.rotateStaleClient(ctx, stale)
	if err != nil {
		return err
	}

	var openResp map[string]any
	var openErr error
	if freshClient.hasResume || !freshClient.hasLoad {
		openResp, openErr = freshClient.call(ctx, "session/resume", map[string]any{
			"sessionId":  sid,
			"cwd":        cwd,
			"mcpServers": []any{},
		})
		if openErr != nil && ctx.Err() == nil && !isStaleWorkerBinaryError(openErr) {
			if fbCwd, fbErr := a.workspace(""); fbErr == nil && fbCwd != cwd {
				if fbResp, retryErr := freshClient.call(ctx, "session/resume", map[string]any{
					"sessionId":  sid,
					"cwd":        fbCwd,
					"mcpServers": []any{},
				}); retryErr == nil {
					cwd = fbCwd
					openResp = fbResp
					openErr = nil
				}
			}
		}
	} else {
		s.mu.Lock()
		s.suppressReplay = true
		s.mu.Unlock()
		openResp, openErr = freshClient.call(ctx, "session/load", map[string]any{
			"sessionId":  sid,
			"cwd":        cwd,
			"mcpServers": []any{},
		})
		s.mu.Lock()
		s.suppressReplay = false
		s.mu.Unlock()
	}
	if openErr != nil {
		return openErr
	}
	if confirmedID := str(openResp, "sessionId"); confirmedID != "" && confirmedID != sid {
		return fmt.Errorf("Antigravity ACP resumed mismatched session ID during stale-binary rotation")
	}

	a.ingestSessionResponse(s, openResp)

	if prevModel != "" && !isInternalWorkerModel(prevModel) {
		_ = a.applyModelOnOpen(ctx, s, freshClient, prevModel)
	}
	if prevEffort != "" {
		_ = a.applyEffortOnOpen(ctx, s, freshClient, prevEffort)
	}
	if prevMode != "" {
		_ = a.applyModeOnOpen(ctx, s, freshClient, prevMode)
	}

	s.mu.Lock()
	if s.closed {
		s.rotating = false
		cleared = true
		s.mu.Unlock()
		if freshClient.hasClose && !freshClient.exited() {
			cCtx, cCancel := context.WithTimeout(context.Background(), 2*time.Second)
			_, _ = freshClient.call(cCtx, "session/close", map[string]any{"sessionId": sid})
			cCancel()
		}
		return fmt.Errorf("Antigravity session closed during stale-binary rotation")
	}
	s.cwd = cwd
	s.client = freshClient
	s.staleBinary = false
	s.isResumed = true
	s.rotating = false
	cleared = true
	s.mu.Unlock()

	a.maybeReapDrainingClient(stale)
	return nil
}

func wUnwrap(err error) error { return err }

func (a *Adapter) handleClientExit(c *acpClient, reason string) {
	a.mu.Lock()
	affected := make([]*session, 0, len(a.sessions))
	for _, s := range a.sessions {
		if s != nil && s.client == c && !s.control && !s.readonly && !s.deleteOnly {
			affected = append(affected, s)
		}
	}
	a.mu.Unlock()

	for _, s := range affected {
		s.mu.Lock()
		skip := s.closed || s.rotating || s.client != c
		s.mu.Unlock()
		if !skip {
			a.failSession(s, reason)
		}
	}
	a.drainingMu.Lock()
	delete(a.drainingClients, c)
	a.drainingMu.Unlock()
}

func (s *session) hasPendingAskQuestionLocked() bool {
	for _, st := range s.toolItems {
		if st != nil && st.name == "ask_question" && st.acpStatus == "pending" && !st.autoReleased {
			return true
		}
	}
	return false
}

func (s *session) hasPendingReactiveAskLocked() bool {
	for _, st := range s.toolItems {
		if st != nil && st.name == "ask_question" && st.acpStatus == "pending" && st.reactiveAsk && !st.autoReleased {
			return true
		}
	}
	return false
}

// isSettledIdleOrErrorLocked reports whether the session has no active turn and
// is either idle or settled after a turn-level error on a still-live ACP
// transport. Transport-exited error sessions return false so ambiguous crashes
// still go through explicit recovery.
func (s *session) isSettledIdleOrErrorLocked() bool {
	if s.closed || s.closing || s.promptRunning || s.activePrompts > 0 || s.command != "" {
		return false
	}
	return s.status == "idle" || (s.status == "error" && s.client != nil && !s.client.exited())
}

func (s *session) notifyPromptIdleLocked() {
	if s.promptWaitCh != nil {
		close(s.promptWaitCh)
		s.promptWaitCh = nil
	}
}

func isDaemonToolInput(rawInput map[string]any) bool {
	if rawInput == nil {
		return false
	}
	if v, ok := rawInput["IsDaemon"].(bool); ok && v {
		return true
	}
	if v, ok := rawInput["is_daemon"].(bool); ok && v {
		return true
	}
	return false
}

func (s *session) hasBackgroundToolOutputLocked() bool {
	for _, st := range s.toolItems {
		if st == nil {
			continue
		}
		if isDaemonToolInput(st.rawInput) {
			continue
		}
		if strings.Contains(st.rawOutput, "Tool is running as a background task") {
			return true
		}
		if st.acpStatus == "failed" || st.acpStatus == "error" || st.acpStatus == "cancelled" {
			continue
		}
		switch st.name {
		case "schedule", "invoke_subagent", "run_workflow":
			return true
		case "swarm":
			if action := strings.ToLower(strings.TrimSpace(str(st.rawInput, "action"))); action == "" || action == "add" {
				return true
			}
		}
	}
	return false
}

func (a *Adapter) failSession(s *session, reason string) {
	s.mu.Lock()
	s.status = "error"
	s.promptRunning = false
	s.activePrompts = 0
	s.reactiveWaiting = false
	s.cancelRequested = false
	s.askReleaseSeq = 0
	s.askReleasing = false
	s.notifyPromptIdleLocked()
	s.reactiveMonitorGen++
	command := s.command
	s.command = ""
	failedCmds := make([]string, 0, len(s.inFlightCommands)+1)
	seenCmd := make(map[string]struct{}, len(s.inFlightCommands)+1)
	for _, cid := range s.inFlightCommands {
		if cid != "" {
			if _, ok := seenCmd[cid]; !ok {
				seenCmd[cid] = struct{}{}
				failedCmds = append(failedCmds, cid)
			}
		}
	}
	s.inFlightCommands = make(map[uint64]string)
	if command != "" {
		if _, ok := seenCmd[command]; !ok {
			failedCmds = append(failedCmds, command)
		}
	}
	id := s.id
	pending := s.approvals
	s.approvals = make(map[string]*pendingApproval)
	flushMsgID, flushText, flushThinking := a.takeActiveMessageLocked(s)
	s.mu.Unlock()

	if id == "" {
		return
	}
	a.emitFinalActiveMessage(s, flushMsgID, flushText, flushThinking)
	for appID, appr := range pending {
		_ = a.event(s, "approval.upsert", map[string]any{
			"id":         appID,
			"agent_id":   a.config.AgentID,
			"session_id": id,
			"state":      "rejected",
			"native_id":  appr.rawID,
		}, "")
	}
	for _, cid := range failedCmds {
		_ = a.event(s, "command.upsert", map[string]any{"id": cid, "state": "unknown", "error": reason}, "")
	}
	_ = a.announce(s)
	_ = a.emitOwner(s, "error", reason)
}

var (
	stuckPromptCheckInterval         = 5 * time.Second
	stuckPromptSilenceGrace          = 10 * time.Second
	stuckPromptIdlePolls             = 2
	reactiveMonitorMaxSilence        = 15 * time.Minute
	reactiveMonitorMaxTotal          = 2 * time.Hour
	askQuestionPendingReleaseGraceNS atomic.Int64
	askQuestionReleaseWaitTimeoutNS  atomic.Int64
)

func init() {
	askQuestionPendingReleaseGraceNS.Store(int64(1200 * time.Millisecond))
	askQuestionReleaseWaitTimeoutNS.Store(int64(3 * time.Second))
}

func getAskQuestionPendingReleaseGrace() time.Duration {
	if ns := askQuestionPendingReleaseGraceNS.Load(); ns > 0 {
		return time.Duration(ns)
	}
	return 1200 * time.Millisecond
}

func getAskQuestionReleaseWaitTimeout() time.Duration {
	if ns := askQuestionReleaseWaitTimeoutNS.Load(); ns > 0 {
		return time.Duration(ns)
	}
	return 3 * time.Second
}

func (a *Adapter) scheduleAskQuestionRelease(s *session, c *acpClient, promptSeq uint64, toolCallID string, reactive bool) {
	grace := getAskQuestionPendingReleaseGrace()
	timer := time.NewTimer(grace)
	defer timer.Stop()

	select {
	case <-timer.C:
	case <-s.eventStop:
		return
	}

	if reactive {
		s.mu.Lock()
		if s.closed || s.client != c || c == nil || c.exited() || s.promptRunning || s.activePrompts > 0 || s.status != "idle" {
			s.mu.Unlock()
			return
		}
		cur := s.toolItems[toolCallID]
		if cur == nil || cur.name != "ask_question" || cur.acpStatus != "pending" || cur.autoReleased {
			s.mu.Unlock()
			return
		}
		sid := s.id
		s.mu.Unlock()

		checkCtx, checkCancel := context.WithTimeout(context.Background(), 2*time.Second)
		act := a.inspectConversationActivity(checkCtx, sid)
		checkCancel()
		if !act.Known || !act.HasStatusColumn || act.RunStatus != "CASCADE_RUN_STATUS_RUNNING" {
			return
		}

		s.mu.Lock()
		if s.closed || s.client != c || c.exited() || s.promptRunning || s.activePrompts > 0 || s.status != "idle" {
			s.mu.Unlock()
			return
		}
		cur = s.toolItems[toolCallID]
		if cur == nil || cur.name != "ask_question" || cur.acpStatus != "pending" || cur.autoReleased {
			s.mu.Unlock()
			return
		}
		cur.autoReleased = true
		s.mu.Unlock()
		_ = c.notify("session/cancel", map[string]any{"sessionId": sid})
		return
	}

	s.mu.Lock()
	if s.closed || s.client != c || c == nil || c.exited() ||
		!s.promptRunning || s.activePrompts == 0 || s.promptSeq != promptSeq || s.cancelRequested {
		s.mu.Unlock()
		return
	}
	cur := s.toolItems[toolCallID]
	if cur == nil || cur.name != "ask_question" || cur.acpStatus != "pending" || cur.autoReleased {
		s.mu.Unlock()
		return
	}
	cur.autoReleased = true
	s.askReleaseSeq = promptSeq
	s.askReleasing = true
	sid := s.id
	s.mu.Unlock()

	if err := c.notify("session/cancel", map[string]any{"sessionId": sid}); err != nil {
		s.mu.Lock()
		if s.askReleaseSeq == promptSeq {
			s.askReleaseSeq = 0
		}
		s.askReleasing = false
		s.notifyPromptIdleLocked()
		s.mu.Unlock()
	}
}

func (a *Adapter) waitForAskReleaseIdle(ctx context.Context, s *session, timeout time.Duration) bool {
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		s.mu.Lock()
		if s.closed || s.client == nil || s.client.exited() ||
			(!s.askReleasing && s.activePrompts == 0 && !s.promptRunning && s.status != "running") {
			s.mu.Unlock()
			return true
		}
		ch := s.promptWaitCh
		if ch == nil {
			ch = make(chan struct{})
			s.promptWaitCh = ch
		}
		s.mu.Unlock()
		select {
		case <-ch:
		case <-timer.C:
			return false
		case <-ctx.Done():
			return false
		case <-s.eventStop:
			return false
		}
	}
}

func (a *Adapter) runPrompt(s *session, c *acpClient, seq uint64, commandID string, blocks []map[string]any) {
	promptStartedAt := time.Now()
	promptCtx, promptCancel := context.WithCancel(context.Background())
	defer promptCancel()

	callDone := make(chan acpCallResult, 1)
	go func() {
		r, e := c.call(promptCtx, "session/prompt", map[string]any{
			"sessionId": s.id,
			"prompt":    blocks,
		})
		callDone <- acpCallResult{result: r, err: e}
	}()

	var resp map[string]any
	var err error
	settledByWatchdog := false

	checkInterval := stuckPromptCheckInterval
	if checkInterval <= 0 {
		checkInterval = 5 * time.Second
	}
	ticker := time.NewTicker(checkInterval)
	defer ticker.Stop()

	consecutiveIdle := 0
waitLoop:
	for {
		select {
		case res := <-callDone:
			resp, err = res.result, res.err
			break waitLoop
		case <-ticker.C:
			s.mu.Lock()
			if s.closed || s.client != c || c.exited() {
				if s.askReleaseSeq == seq {
					s.askReleaseSeq = 0
					s.askReleasing = false
					s.notifyPromptIdleLocked()
				}
				s.mu.Unlock()
				promptCancel()
				<-callDone
				return
			}
			sid := s.id
			lastUpd := s.lastUpdateAt
			hasPendingAppr := len(s.approvals) > 0
			hasPendingAsk := s.hasPendingAskQuestionLocked()
			s.mu.Unlock()

			if hasPendingAppr || hasPendingAsk || lastUpd.IsZero() || !lastUpd.After(promptStartedAt) || time.Since(lastUpd) < stuckPromptSilenceGrace {
				consecutiveIdle = 0
				continue
			}

			checkCtx, checkCancel := context.WithTimeout(context.Background(), 2*time.Second)
			act := a.inspectConversationActivity(checkCtx, sid)
			checkCancel()

			if act.Known && act.HasStatusColumn && !act.Killed && act.RunStatus == "CASCADE_RUN_STATUS_IDLE" && !act.HasRunningSubagents && !act.ActiveForReactive {
				consecutiveIdle++
				if consecutiveIdle >= stuckPromptIdlePolls {
					s.mu.Lock()
					stillQuiet := !s.closed && s.client == c && len(s.approvals) == 0 && !s.hasPendingAskQuestionLocked() &&
						!s.lastUpdateAt.IsZero() && s.lastUpdateAt.After(promptStartedAt) && time.Since(s.lastUpdateAt) >= stuckPromptSilenceGrace
					s.mu.Unlock()
					if stillQuiet {
						settledByWatchdog = true
						promptCancel()
						<-callDone
						resp = map[string]any{"stopReason": "end_turn"}
						err = nil
						break waitLoop
					}
					consecutiveIdle = 0
				}
			} else {
				consecutiveIdle = 0
			}
		}
	}

	s.enqueue(func() {
		s.mu.Lock()
		if s.closed || s.client != c {
			if s.askReleaseSeq == seq {
				s.askReleaseSeq = 0
				s.askReleasing = false
				s.notifyPromptIdleLocked()
			}
			s.mu.Unlock()
			return
		}
		// If handleClientExit already marked error on transport EOF, do not overwrite with idle.
		if c.exited() && err != nil {
			if s.askReleaseSeq == seq {
				s.askReleaseSeq = 0
				s.askReleasing = false
				s.notifyPromptIdleLocked()
			}
			s.mu.Unlock()
			return
		}

		releaseOwned := s.askReleaseSeq == seq
		autoReleasedAsk := releaseOwned && !s.cancelRequested
		if releaseOwned {
			s.askReleaseSeq = 0
		}
		defer func() {
			if releaseOwned {
				s.mu.Lock()
				s.askReleasing = false
				s.notifyPromptIdleLocked()
				s.mu.Unlock()
			}
		}()

		delete(s.inFlightCommands, seq)
		if s.activePrompts > 0 {
			s.activePrompts--
		}
		stillInFlight := s.activePrompts > 0
		s.promptRunning = stillInFlight

		stopReason := str(resp, "stopReason")
		nextStatus := "idle"
		cmdState := "completed"
		var cmdErr any
		if err != nil {
			var rpcErr *acpRPCError
			if asACPRPCError(err, &rpcErr) && strings.Contains(strings.ToLower(rpcErr.Message), "cancel") {
				if autoReleasedAsk {
					err = nil
					nextStatus = "idle"
					cmdState = "completed"
					cmdErr = nil
				} else {
					nextStatus = "idle"
					cmdState = "failed"
					cmdErr = rpcErr.Message
				}
			} else if isStaleWorkerBinaryError(err) {
				s.staleBinary = true
				c.markStaleBinary()
				nextStatus = "idle"
				cmdState = "failed"
				cmdErr = err.Error()
			} else {
				nextStatus = "error"
				cmdState = "failed"
				cmdErr = err.Error()
			}
		} else if stopReason == "cancelled" || stopReason == "canceled" || (!stillInFlight && s.cancelRequested) {
			if autoReleasedAsk {
				nextStatus = "idle"
				cmdState = "completed"
				cmdErr = nil
			} else {
				nextStatus = "idle"
				cmdState = "failed"
				cmdErr = "cancelled"
			}
		}

		if stillInFlight {
			// Another concurrent session/prompt (e.g., an active steering turn or an
			// earlier prompt still running) owns the live session. Keep status running
			// and preserve live tool state; only record this prompt's usage & receipt.
			s.mu.Unlock()
			_ = a.emitUsage(s, resp)
			if commandID != "" {
				_ = a.event(s, "command.upsert", map[string]any{
					"id":    commandID,
					"state": cmdState,
					"error": cmdErr,
				}, "")
			}
			return
		}

		awaitingInput := err == nil && cmdState == "completed" && (s.hasPendingAskQuestionLocked() || autoReleasedAsk)
		hasBgTool := err == nil && cmdState == "completed" && !awaitingInput && s.hasBackgroundToolOutputLocked()

		flushMsgID, flushText, flushThinking := a.takeActiveMessageLocked(s)

		pending := s.approvals
		s.approvals = make(map[string]*pendingApproval)
		sid := s.id
		s.mu.Unlock()

		a.emitFinalActiveMessage(s, flushMsgID, flushText, flushThinking)

		for appID, appr := range pending {
			_ = a.event(s, "approval.upsert", map[string]any{
				"id":         appID,
				"agent_id":   a.config.AgentID,
				"session_id": sid,
				"state":      "rejected",
				"native_id":  appr.rawID,
			}, "")
		}
		if settledByWatchdog {
			uCtx, uCancel := context.WithTimeout(context.Background(), 4*time.Second)
			a.emitSessionUsageSnapshot(uCtx, s)
			uCancel()
		} else {
			_ = a.emitUsage(s, resp)
		}

		stillActive := false
		if !settledByWatchdog && err == nil && cmdState == "completed" && !awaitingInput {
			checkCtx, checkCancel := context.WithTimeout(context.Background(), 2*time.Second)
			stillActive = a.isConversationStillActive(checkCtx, sid) || hasBgTool
			checkCancel()
		}

		s.mu.Lock()
		if s.closed || s.client != c {
			s.mu.Unlock()
			return
		}
		if s.activePrompts > 0 || s.promptRunning {
			// A steering prompt started while we were checking reactive completion.
			// Keep the session running for the new owner and only finalize this command.
			s.mu.Unlock()
			if commandID != "" {
				_ = a.event(s, "command.upsert", map[string]any{
					"id":    commandID,
					"state": cmdState,
					"error": cmdErr,
				}, "")
			}
			return
		}
		if s.hasPendingAskQuestionLocked() || (autoReleasedAsk && err == nil && cmdState == "completed") {
			awaitingInput = true
			stillActive = false
		}
		if s.cancelRequested && cmdState == "completed" {
			cmdState = "failed"
			cmdErr = "cancelled"
			stillActive = false
			awaitingInput = false
		}
		if stillActive {
			s.status = "running"
			s.command = commandID
			s.reactiveWaiting = true
			s.reactiveMonitorGen++
			gen := s.reactiveMonitorGen
			s.lastUpdateAt = time.Now()
			s.mu.Unlock()
			go a.monitorReactiveCompletion(s, c, gen)
			return
		}

		s.reactiveWaiting = false
		s.cancelRequested = false
		s.command = ""
		s.status = nextStatus
		s.mu.Unlock()

		if commandID != "" {
			cmdPayload := map[string]any{
				"id":    commandID,
				"state": cmdState,
				"error": cmdErr,
			}
			if awaitingInput {
				cmdPayload["awaiting_input"] = true
			}
			_ = a.event(s, "command.upsert", cmdPayload, "")
		}
		_ = a.announce(s)
		_ = a.emitOwner(s, nextStatus, "")
	})
}

func (a *Adapter) monitorReactiveCompletion(s *session, c *acpClient, gen uint64) {
	delays := []time.Duration{
		200 * time.Millisecond,
		400 * time.Millisecond,
		800 * time.Millisecond,
		1200 * time.Millisecond,
	}
	startedAt := time.Now()
	maxSilence := reactiveMonitorMaxSilence
	if maxSilence <= 0 {
		maxSilence = 15 * time.Minute
	}
	maxTotal := reactiveMonitorMaxTotal
	if maxTotal <= 0 {
		maxTotal = 2 * time.Hour
	}

	timer := time.NewTimer(delays[0])
	defer func() {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
	}()

	var clientDone <-chan struct{}
	if c != nil {
		clientDone = c.done
	}

	step := 0
	for {
		if step > 0 {
			delay := delays[len(delays)-1]
			if step < len(delays) {
				delay = delays[step]
			}
			timer.Reset(delay)
		}
		step++

		select {
		case <-timer.C:
		case <-s.eventStop:
			return
		case <-clientDone:
			return
		}

		s.mu.Lock()
		if s.closed || s.client != c || !s.reactiveWaiting || s.reactiveMonitorGen != gen {
			s.mu.Unlock()
			return
		}
		sid := s.id
		lastUpd := s.lastUpdateAt
		cancelReq := s.cancelRequested
		cancelAt := s.cancelAt
		s.mu.Unlock()

		if c == nil || c.exited() {
			return
		}

		hardTimedOut := time.Since(startedAt) >= maxTotal || (!lastUpd.IsZero() && time.Since(lastUpd) >= maxSilence)
		if !hardTimedOut {
			checkCtx, checkCancel := context.WithTimeout(context.Background(), 2*time.Second)
			active := a.isConversationStillActive(checkCtx, sid)
			checkCancel()

			if active {
				if cancelReq && !cancelAt.IsZero() && time.Since(cancelAt) > 3*time.Second && time.Since(lastUpd) > 1500*time.Millisecond {
					active = false
				} else {
					continue
				}
			}

			if !lastUpd.IsZero() && time.Since(lastUpd) < 350*time.Millisecond {
				continue
			}
		}

		done := make(chan bool, 1)
		s.enqueue(func() {
			s.mu.Lock()
			if s.closed || s.client != c || !s.reactiveWaiting || s.reactiveMonitorGen != gen {
				s.mu.Unlock()
				done <- true
				return
			}
			if !hardTimedOut && !s.lastUpdateAt.IsZero() && time.Since(s.lastUpdateAt) < 300*time.Millisecond {
				s.mu.Unlock()
				done <- false
				return
			}
			awaitingInput := s.hasPendingAskQuestionLocked()
			wasCancelled := s.cancelRequested
			cmdID := s.command
			s.reactiveWaiting = false
			s.cancelRequested = false
			s.command = ""
			s.status = "idle"
			flushMsgID, flushText, flushThinking := a.takeActiveMessageLocked(s)
			s.mu.Unlock()

			a.emitFinalActiveMessage(s, flushMsgID, flushText, flushThinking)

			uCtx, uCancel := context.WithTimeout(context.Background(), 4*time.Second)
			a.emitSessionUsageSnapshot(uCtx, s)
			uCancel()

			if cmdID != "" {
				cmdState := "completed"
				var cmdErr any
				if wasCancelled {
					cmdState = "failed"
					cmdErr = "cancelled"
				}
				cmdPayload := map[string]any{
					"id":    cmdID,
					"state": cmdState,
					"error": cmdErr,
				}
				if awaitingInput && !wasCancelled {
					cmdPayload["awaiting_input"] = true
				}
				_ = a.event(s, "command.upsert", cmdPayload, "")
			}
			_ = a.announce(s)
			_ = a.emitOwner(s, "idle", "")
			done <- true
		})

		select {
		case finished := <-done:
			if finished {
				return
			}
		case <-s.eventDone:
			return
		case <-clientDone:
			return
		}
	}
}

func (a *Adapter) interrupt(s *session) (core.Result, error) {
	s.mu.Lock()
	if s.control || s.readonly || s.deleteOnly || s.closed {
		s.mu.Unlock()
		return core.Result{}, core.RejectBeforeDispatch("Antigravity interrupt requires an owned CLI conversation")
	}
	if s.status != "running" && s.status != "waiting_approval" {
		res := a.resultUnlocked(s)
		s.mu.Unlock()
		res.Payload["accepted"] = true
		res.Payload["interrupted"] = false
		return res, nil
	}
	s.cancelRequested = true
	s.cancelAt = time.Now()
	c := s.client
	s.mu.Unlock()

	if c == nil || c.exited() {
		return core.Result{}, fmt.Errorf("Antigravity ACP transport is unavailable")
	}
	if err := c.notify("session/cancel", map[string]any{"sessionId": s.id}); err != nil {
		return core.Result{}, err
	}
	res := a.result(s)
	res.Payload["accepted"] = true
	res.Payload["interrupted"] = true
	return res, nil
}

func (a *Adapter) resultUnlocked(s *session) core.Result {
	state := "owned"
	if s.readonly {
		state = "readonly"
	}
	payload := map[string]any{
		"session_id":        s.id,
		"source_session_id": s.id,
		"agent_id":          a.config.AgentID,
		"source_id":         a.config.AgentID,
		"runtime_id":        a.config.AgentID,
		"name":              a.agentName(),
		"runtime_control":   s.control,
		"control_state":     state,
		"workspace":         s.cwd,
		"model":             s.model,
		"effort":            s.effort,
	}
	if a.config.ConnectionID != "" {
		payload["connection_id"] = a.config.ConnectionID
	}
	return core.Result{SessionID: s.id, Status: s.status, Payload: payload}
}

func (a *Adapter) Command(ctx context.Context, r core.Request) (core.Result, error) {
	if err := ctx.Err(); err != nil {
		return core.Result{}, err
	}
	a.mu.Lock()
	s := a.sessions[r.SessionID]
	a.mu.Unlock()
	if s == nil {
		return core.Result{}, fmt.Errorf("Antigravity conversation not owned")
	}
	result := a.result(s)
	switch r.Action {
	case "session.delete":
		return a.deleteConversation(ctx, s)
	case "session.move_workspace":
		return a.moveConversationWorkspace(ctx, s, str(r.Fields, "workspace"))
	case "session.interrupt":
		return a.interrupt(s)
	case "session.approve":
		return a.respondApproval(s, options(r))
	case "session.models":
		s.mu.Lock()
		sessModels := cloneModelsSlice(s.models)
		s.mu.Unlock()
		if len(sessModels) > 0 {
			result.Payload["items"] = sessModels
			return result, nil
		}
		items, err := a.models(ctx)
		result.Payload["items"] = items
		return result, err
	case "session.commands":
		if s.control || s.deleteOnly || s.transportExited() {
			return core.Result{}, core.ErrSessionNotOwned
		}
		s.mu.Lock()
		cmds := cloneModelsSlice(s.availableCommands)
		s.mu.Unlock()
		result.Payload["items"] = cmds
		return result, nil
	case "session.model.read":
		if s.deleteOnly || s.transportExited() {
			return core.Result{}, core.ErrSessionNotOwned
		}
		s.mu.Lock()
		levels := append([]string{}, s.thoughtLevels...)
		s.mu.Unlock()
		result.Payload["provider"] = "antigravity"
		result.Payload["model_switch_supported"] = !s.control && !s.readonly
		result.Payload["reasoning_switch_supported"] = !s.control && !s.readonly && len(levels) > 0
		if len(levels) > 0 {
			result.Payload["supported_efforts"] = levels
		}
		result.Payload["read_only"] = s.readonly
		if s.readonly {
			result.Payload["detail"] = "此会话来自 Antigravity 桌面版，可读取历史；agy CLI 无法续聊，请新建 Antigravity 会话。"
		}
		return result, nil
	case "session.approval.read":
		return a.readApproval(s)
	case "session.approval.set":
		return a.switchApproval(ctx, s, options(r))
	case "session.model.set":
		return a.switchModel(ctx, s, options(r))
	case "session.reasoning.set":
		return a.switchReasoning(ctx, s, options(r))
	case "session.history_page":
		if s.control {
			return core.Result{}, fmt.Errorf("control binding has no history")
		}
		limit := 50
		if v, ok := intVal(r.Fields["limit"]); ok {
			limit = v
		}
		before := str(r.Fields, "before")
		items, next, err := a.readSessionHistory(ctx, s.id, before, limit, s.readonly)
		if err != nil && errors.Is(err, os.ErrNotExist) && !s.readonly && before == "" {
			items = []map[string]any{}
			next = nil
			err = nil
		}
		if err == nil && before == "" {
			uCtx, uCancel := context.WithTimeout(ctx, 4*time.Second)
			a.emitSessionUsageSnapshot(uCtx, s)
			uCancel()
		}
		result.Payload["items"] = items
		result.Payload["next_cursor"] = next
		result.Payload["has_more"] = next != nil
		return result, err
	case "session.send", "session.steer":
		if s.readonly {
			return core.Result{}, core.RejectBeforeDispatch("Antigravity desktop conversation is history-only; create a CLI conversation to chat")
		}
		if s.control {
			return core.Result{}, core.RejectBeforeDispatch("control binding cannot send")
		}
		if s.deleteOnly || s.transportExited() {
			return core.Result{}, core.ErrSessionNotOwned
		}
		p := options(r)
		for _, key := range []string{"model", "effort", "provider"} {
			if str(p, key) != "" {
				return core.Result{}, core.RejectBeforeDispatch(fmt.Sprintf("Antigravity cannot override %s per turn; switch session policy first", key))
			}
		}
		idleOnly, _ := p["idle_only"].(bool)
		steerOnly := r.Action == "session.steer"
		if !steerOnly {
			steerOnly, _ = p["guidance_only"].(bool)
		}

		if !steerOnly && !idleOnly {
			s.mu.Lock()
			releaseClient := s.client
			canCheckRelease := !s.closed && !s.deletePending && !s.rotating && releaseClient != nil && !releaseClient.exited()
			needCancel := false
			needWait := false
			needReactiveCheck := false
			releaseSeq := uint64(0)
			if canCheckRelease && (s.promptRunning || s.activePrompts > 0 || s.askReleasing) {
				if s.hasPendingAskQuestionLocked() && !s.cancelRequested {
					for _, st := range s.toolItems {
						if st != nil && st.name == "ask_question" && st.acpStatus == "pending" && !st.autoReleased {
							st.autoReleased = true
						}
					}
					if s.askReleaseSeq == 0 {
						s.askReleaseSeq = s.promptSeq
					}
					releaseSeq = s.askReleaseSeq
					s.askReleasing = true
					needCancel = true
					needWait = true
				} else if s.askReleasing || s.askReleaseSeq != 0 {
					needWait = true
				}
			} else if canCheckRelease && s.status == "idle" && !s.promptRunning && s.activePrompts == 0 && s.hasPendingReactiveAskLocked() {
				needReactiveCheck = true
			}
			s.mu.Unlock()
			if needCancel {
				if err := releaseClient.notify("session/cancel", map[string]any{"sessionId": s.id}); err != nil {
					s.mu.Lock()
					if s.askReleaseSeq == releaseSeq {
						s.askReleaseSeq = 0
					}
					s.askReleasing = false
					s.notifyPromptIdleLocked()
					s.mu.Unlock()
					needWait = false
				}
			}
			if needWait {
				a.waitForAskReleaseIdle(ctx, s, getAskQuestionReleaseWaitTimeout())
			}
			if needReactiveCheck {
				checkCtx, checkCancel := context.WithTimeout(ctx, 2*time.Second)
				act := a.inspectConversationActivity(checkCtx, s.id)
				checkCancel()
				if act.Known && act.HasStatusColumn && act.RunStatus == "CASCADE_RUN_STATUS_RUNNING" {
					s.mu.Lock()
					cancelReactive := !s.closed && s.client == releaseClient && !releaseClient.exited() &&
						s.status == "idle" && !s.promptRunning && s.activePrompts == 0 && s.hasPendingReactiveAskLocked()
					if cancelReactive {
						for _, st := range s.toolItems {
							if st != nil && st.name == "ask_question" && st.acpStatus == "pending" && st.reactiveAsk && !st.autoReleased {
								st.autoReleased = true
							}
						}
					}
					s.mu.Unlock()
					if cancelReactive {
						_ = releaseClient.notify("session/cancel", map[string]any{"sessionId": s.id})
						select {
						case <-time.After(50 * time.Millisecond):
						case <-ctx.Done():
						}
					}
				}
			}
		}

		if !steerOnly {
			s.mu.Lock()
			checkClient := s.client
			canRotate := !s.closed && !s.deletePending && !s.rotating &&
				s.isSettledIdleOrErrorLocked() &&
				!s.hasPendingAskQuestionLocked() && checkClient != nil && !checkClient.exited()
			markedStale := s.staleBinary
			s.mu.Unlock()
			if canRotate && (markedStale || a.isClientBinaryStale(ctx, checkClient)) {
				if rotErr := a.rotateIdleSession(ctx, s, checkClient); rotErr != nil {
					return core.Result{}, mapRPCErrorToPreDispatch(rotErr)
				}
			}
		}

		s.mu.Lock()
		c := s.client
		allowImages := c == nil || c.promptImage
		if s.closed || s.closing || s.deletePending || s.rotating || c == nil || c.exited() {
			s.mu.Unlock()
			return core.Result{}, core.RejectBeforeDispatch("Antigravity conversation is not idle")
		}
		steering := false
		switch s.status {
		case "idle", "error":
			if steerOnly {
				s.mu.Unlock()
				return core.Result{}, core.RejectBeforeDispatch("Antigravity steer requires a running turn")
			}
			if idleOnly && s.status != "idle" {
				s.mu.Unlock()
				return core.Result{}, core.RejectBeforeDispatch("Antigravity conversation is not idle")
			}
			if s.promptRunning || s.activePrompts > 0 {
				s.mu.Unlock()
				return core.Result{}, core.RejectBeforeDispatch("Antigravity conversation is not idle")
			}
		case "running":
			if idleOnly {
				s.mu.Unlock()
				return core.Result{}, core.RejectBeforeDispatch("Antigravity conversation is not idle")
			}
			steering = true
		case "waiting_approval":
			s.mu.Unlock()
			return core.Result{}, core.RejectBeforeDispatch("Antigravity conversation is waiting for approval; respond before sending")
		default:
			s.mu.Unlock()
			return core.Result{}, core.RejectBeforeDispatch("Antigravity conversation is not idle")
		}
		blocks, bErr := buildACPPromptBlocks(p, allowImages)
		if bErr != nil {
			s.mu.Unlock()
			return core.Result{}, bErr
		}
		cmdID := str(p, "command_id")
		var prevReactiveCmd string
		if steering && s.reactiveWaiting && s.activePrompts == 0 && s.command != "" && s.command != cmdID {
			prevReactiveCmd = s.command
		}
		s.promptSeq++
		seq := s.promptSeq
		s.activePrompts++
		s.promptRunning = true
		s.status = "running"
		s.reactiveWaiting = false
		s.cancelRequested = false
		s.reactiveMonitorGen++
		s.command = cmdID
		if cmdID != "" {
			if s.inFlightCommands == nil {
				s.inFlightCommands = make(map[uint64]string)
			}
			s.inFlightCommands[seq] = cmdID
		}
		flushMsgID, flushText, flushThinking := a.takeActiveMessageLocked(s)
		if !steering {
			preserved := make(map[string]*acpToolState)
			for k, st := range s.toolItems {
				if st != nil && st.name == "ask_question" && st.questionEmitted {
					preserved[k] = st
				}
			}
			s.toolItems = preserved
		}
		s.mu.Unlock()

		a.emitFinalActiveMessage(s, flushMsgID, flushText, flushThinking)

		if prevReactiveCmd != "" {
			_ = a.event(s, "command.upsert", map[string]any{
				"id":    prevReactiveCmd,
				"state": "completed",
				"error": nil,
			}, "")
		}
		_ = a.announce(s)
		go a.runPrompt(s, c, seq, cmdID, blocks)

		result = a.result(s)
		result.Payload["accepted"] = true
		if steering {
			result.Payload["steered"] = true
		}
		return result, nil
	case "session.close":
		s.mu.Lock()
		if !s.isSettledIdleOrErrorLocked() {
			s.mu.Unlock()
			return core.Result{}, core.RejectBeforeDispatch("Antigravity active or ambiguous session cannot close")
		}
		s.closing = true
		c := s.client
		isRealSession := !s.control && !s.readonly && !s.deleteOnly
		s.mu.Unlock()

		if isRealSession && c != nil && !c.exited() && c.hasClose {
			closeCtx, closeCancel := context.WithTimeout(ctx, 5*time.Second)
			_, closeErr := c.call(closeCtx, "session/close", map[string]any{"sessionId": s.id})
			closeCancel()
			if closeErr != nil && !c.exited() {
				var rpcErr *acpRPCError
				if !asACPRPCError(closeErr, &rpcErr) || rpcErr.Code != -32601 {
					// Roll back closing state so failed RPC does not leave a permanent zombie session.
					s.mu.Lock()
					s.closing = false
					s.mu.Unlock()
					return core.Result{}, closeErr
				}
			}
		}

		s.mu.Lock()
		s.closing = false
		s.closed = true
		s.askReleaseSeq = 0
		s.askReleasing = false
		s.notifyPromptIdleLocked()
		s.mu.Unlock()
		s.stopWorker()

		a.mu.Lock()
		if a.sessions[s.id] == s {
			delete(a.sessions, s.id)
		}
		a.mu.Unlock()
		a.maybeReapDrainingClient(c)
		result.Payload["closed"] = true
		result.Payload["termination_confirmed"] = true
		return result, nil
	default:
		return core.Result{}, core.RejectBeforeDispatch(fmt.Sprintf("Antigravity ACP transport does not support %s", r.Action))
	}
}

func (a *Adapter) Snapshot() map[string]core.Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := map[string]core.Result{}
	for id, s := range a.sessions {
		out[id] = a.result(s)
	}
	return out
}

func (a *Adapter) Close() error {
	a.mu.Lock()
	a.closed = true
	sessions := make([]*session, 0, len(a.sessions))
	for _, s := range a.sessions {
		sessions = append(sessions, s)
	}
	flights := make([]*openSessionFlight, 0, len(a.openingFlights))
	for _, f := range a.openingFlights {
		if f != nil {
			flights = append(flights, f)
		}
	}
	a.mu.Unlock()

	for _, f := range flights {
		if f.cancel != nil {
			f.cancel()
		}
	}

	for _, s := range sessions {
		s.mu.Lock()
		s.closed = true
		s.askReleaseSeq = 0
		s.askReleasing = false
		s.notifyPromptIdleLocked()
		s.mu.Unlock()
		s.stopWorker()
	}

	a.acpMu.Lock()
	clients := a.takeAllClientsLocked()
	a.acpMu.Unlock()

	var firstErr error
	for _, c := range clients {
		if err := c.forceClose(); err != nil && firstErr == nil {
			firstErr = err
		}
		<-c.done
	}
	for _, f := range flights {
		<-f.done
	}
	return firstErr
}

func (a *Adapter) Shutdown(ctx context.Context) ([]string, error) {
	return a.shutdown(ctx, false)
}

func (a *Adapter) ForceShutdown(ctx context.Context) ([]string, error) {
	return a.shutdown(ctx, true)
}

func (a *Adapter) shutdown(ctx context.Context, force bool) ([]string, error) {
	a.mu.Lock()
	if !force && (len(a.opening) > 0 || len(a.openingFlights) > 0) {
		a.mu.Unlock()
		return nil, core.RejectBeforeDispatch("Antigravity attach in progress")
	}
	var cancelFlights []*openSessionFlight
	if force {
		for _, f := range a.openingFlights {
			if f != nil {
				cancelFlights = append(cancelFlights, f)
			}
		}
	}
	for _, s := range a.sessions {
		if !force && a.result(s).Status != "idle" {
			a.mu.Unlock()
			return nil, core.RejectBeforeDispatch("Antigravity still has a session that is not confirmed idle")
		}
	}
	ids := make([]string, 0, len(a.sessions))
	sessions := make([]*session, 0, len(a.sessions))
	for id, s := range a.sessions {
		ids = append(ids, id)
		sessions = append(sessions, s)
	}
	a.mu.Unlock()

	a.acpMu.Lock()
	clients := a.listAllClientsLocked()
	if !force {
		for _, c := range clients {
			c.mu.Lock()
			stopping := c.stopRequested
			c.mu.Unlock()
			if stopping {
				a.acpMu.Unlock()
				return nil, core.RejectBeforeDispatch("Antigravity is still waiting for confirmation of a forced stop")
			}
		}
		a.client = nil
		a.clearDrainingClients()
		a.perSessionUnsupported = false
	}
	a.acpMu.Unlock()

	if force && len(cancelFlights) > 0 {
		for _, f := range cancelFlights {
			if f.cancel != nil {
				f.cancel()
			}
		}
	}

	if force && len(clients) > 0 {
		for _, c := range clients {
			if err := c.stopActive(ctx); err != nil {
				return nil, err
			}
		}
		a.acpMu.Lock()
		a.client = nil
		a.clearDrainingClients()
		a.perSessionUnsupported = false
		a.acpMu.Unlock()
	}
	for _, s := range sessions {
		s.mu.Lock()
		s.closed = true
		sc := s.client
		isRealSession := !s.control && !s.readonly && !s.deleteOnly
		wasActive := s.status != "idle" || s.command != "" || len(s.approvals) != 0
		s.mu.Unlock()
		s.stopWorker()
		if force && isRealSession && wasActive {
			a.failSession(s, "Antigravity was forcibly restarted")
		}
		if !force && isRealSession && sc != nil && !sc.exited() && sc.hasClose {
			_, _ = sc.call(ctx, "session/close", map[string]any{"sessionId": s.id})
		}
	}

	if !force && len(clients) > 0 {
		for _, c := range clients {
			if err := c.closeIdle(ctx); err != nil {
				return nil, err
			}
		}
	}

	a.mu.Lock()
	for _, id := range ids {
		delete(a.sessions, id)
	}
	a.mu.Unlock()
	return ids, nil
}
