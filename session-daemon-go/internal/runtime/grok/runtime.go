package grok

import (
	nativeprocess "astrorder.dev/session-daemon/internal/process"
	"astrorder.dev/session-daemon/internal/transport/ssh"
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	platform "runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	core "astrorder.dev/session-daemon/internal/runtime"
)

var approvalMethods = map[string]struct{}{
	"item/permissions/requestApproval":      {},
	"item/commandExecution/requestApproval": {},
	"item/fileChange/requestApproval":       {},
	"session/request_permission":            {},
}

type EmitFunc func(sessionID, event string, payload map[string]any, status string) error

type Config struct {
	Executable   string
	Arguments    []string
	Workspace    string
	Allowed      []string
	AgentID      string
	AgentName    string
	ConnectionID string
	Emit         func(sessionID, event string, payload map[string]any, status string) error
}

type pendingRequest struct {
	response chan map[string]any
	err      chan error
}

type client struct {
	command         *exec.Cmd
	owner           *nativeprocess.CommandOwner
	processDone     chan struct{}
	cleanupErr      error
	closeOnce       sync.Once
	closeErr        error
	onClosed        func()
	onClosedOnce    sync.Once
	sshClose        func() error
	stderrBuf       string
	stderrFn        func() string
	stdin           io.WriteCloser
	writeMu         sync.Mutex
	mu              sync.Mutex
	pending         map[int]pendingRequest
	nextID          int
	closed          bool
	transportFailed bool
	onNotification  func(frame map[string]any)
	onFailure       func(error) func()
	terminalEmit    func()
	events          chan func()
	eventStop       chan struct{}
	eventDone       chan struct{}
	stopOnce        sync.Once
	done            chan struct{}
}

func newClient(cmd *exec.Cmd, stdin io.WriteCloser, onNotification func(map[string]any)) *client {
	c := &client{
		command:        cmd,
		stdin:          stdin,
		pending:        make(map[int]pendingRequest),
		nextID:         1,
		onNotification: onNotification,
		done:           make(chan struct{}),
		events:         make(chan func(), 256), eventStop: make(chan struct{}), eventDone: make(chan struct{}),
	}
	go c.dispatchEvents()
	return c
}

func (c *client) request(ctx context.Context, method string, params map[string]any) (map[string]any, error) {
	c.mu.Lock()
	if c.closed || c.transportFailed || c.stdin == nil {
		c.mu.Unlock()
		return nil, fmt.Errorf("grok runtime is closed")
	}
	id := c.nextID
	c.nextID++
	waiter := pendingRequest{response: make(chan map[string]any, 1), err: make(chan error, 1)}
	c.pending[id] = waiter
	c.mu.Unlock()

	frame := map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}
	if err := c.send(frame); err != nil {
		c.removePending(id)
		return nil, err
	}

	select {
	case response := <-waiter.response:
		return response, nil
	case err := <-waiter.err:
		return nil, err
	case <-ctx.Done():
		c.removePending(id)
		return nil, ctx.Err()
	}
}

func (c *client) removePending(id int) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

func (c *client) send(frame map[string]any) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.Lock()
	if c.closed || c.transportFailed || c.stdin == nil {
		c.mu.Unlock()
		return fmt.Errorf("grok runtime is closed")
	}
	stdin := c.stdin
	c.mu.Unlock()
	return json.NewEncoder(stdin).Encode(frame)
}

func (c *client) failPending(err error) {
	c.mu.Lock()
	pending := c.pending
	c.pending = make(map[int]pendingRequest)
	c.mu.Unlock()
	for _, waiter := range pending {
		waiter.err <- err
	}
}

func (c *client) readLoop(stdout io.Reader) {
	decoder := json.NewDecoder(stdout)
	decoder.UseNumber()
	for {
		var frame map[string]any
		if err := decoder.Decode(&frame); err != nil {
			c.fail(err)
			return
		}

		// Response to a request sent by client
		if _, hasMethod := frame["method"].(string); !hasMethod {
			if idVal, hasID := frame["id"]; hasID {
				id := toInt(idVal)
				c.mu.Lock()
				waiter, exists := c.pending[id]
				delete(c.pending, id)
				c.mu.Unlock()

				if exists && waiter.response != nil {
					if rpcErr, ok := frame["error"]; ok {
						waiter.err <- fmt.Errorf("grok RPC error: %v", rpcErr)
						continue
					}
					if rawResult, ok := frame["result"]; ok {
						if resMap, isMap := rawResult.(map[string]any); isMap {
							waiter.response <- resMap
						} else {
							waiter.response <- map[string]any{"value": rawResult}
						}
						continue
					}
					waiter.err <- fmt.Errorf("grok response missing result")
				}
				continue
			}
		} else {
			// Method is present: either a server request (has id) or a notification (no id)
			if c.onNotification != nil {
				if !c.queueEvent(func() { c.onNotification(frame) }) {
					return
				}
			}
			continue
		}
	}
}

func (c *client) drainStderr(r io.Reader) {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if len(line) > 500 {
			line = line[len(line)-500:]
		}
		c.mu.Lock()
		c.stderrBuf = line
		c.mu.Unlock()
	}
}

func (c *client) transportExited() bool {
	if c == nil {
		return true
	}
	if c.processDone != nil {
		select {
		case <-c.processDone:
		default:
			return false
		}
	}
	if c.eventDone != nil {
		select {
		case <-c.eventDone:
		default:
			return false
		}
	}
	return true
}

func (c *client) close() error {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.closed = true
		stdin, owner, done, sshClose := c.stdin, c.owner, c.processDone, c.sshClose
		c.mu.Unlock()
		c.stopOnce.Do(func() { close(c.eventStop) })
		close(c.done)
		c.failPending(fmt.Errorf("grok runtime is closed"))
		if owner != nil {
			c.closeErr = owner.Close()
		} else if stdin != nil {
			_ = stdin.Close()
		}
		if done != nil {
			if owner == nil && sshClose != nil {
				select {
				case <-done:
					c.mu.Lock()
					c.closeErr = errors.Join(c.closeErr, c.cleanupErr)
					c.mu.Unlock()
				case <-time.After(200 * time.Millisecond):
					_ = sshClose()
					select {
					case <-done:
						c.mu.Lock()
						c.closeErr = errors.Join(c.closeErr, c.cleanupErr)
						c.mu.Unlock()
					case <-time.After(5 * time.Second):
						c.closeErr = errors.Join(c.closeErr, fmt.Errorf("grok native process exit was not confirmed"))
					}
				}
			} else {
				select {
				case <-done:
					c.mu.Lock()
					c.closeErr = errors.Join(c.closeErr, c.cleanupErr)
					c.mu.Unlock()
				case <-time.After(5 * time.Second):
					c.closeErr = errors.Join(c.closeErr, fmt.Errorf("grok native process exit was not confirmed"))
				}
			}
		}
		select {
		case <-c.eventDone:
		case <-time.After(time.Second):
			c.closeErr = errors.Join(c.closeErr, fmt.Errorf("grok projection dispatcher did not exit"))
		}
		if (c.closeErr == nil || c.transportExited()) && c.onClosed != nil {
			c.onClosedOnce.Do(c.onClosed)
		}
	})
	return c.closeErr
}

type pendingApproval struct {
	nativeID   any
	method     string
	params     map[string]any
	approvalID string
}

type promptCaps struct {
	image           bool
	audio           bool
	embeddedContext bool
}

const (
	maxCachedToolCalls    = 256
	historyCacheTTL       = 30 * time.Second
	maxHistoryCacheSuites = 16
)

type cachedHistorySnapshot struct {
	items     []map[string]any
	fetchedAt time.Time
	workspace string
}

type ownedSession struct {
	failed           bool
	closed           bool
	control          bool
	registered       bool
	sessionID        string
	workspace        string
	client           *client
	mu               sync.Mutex
	status           string
	promptCancel     context.CancelFunc
	promptRunning    bool
	activeCommandID  string
	models           []map[string]any
	model            string
	effort           string
	commands         []map[string]any
	lastError        string
	pendingApprovals map[string]*pendingApproval
	approvalKinds    map[string]string
	approvalMode     string
	availableModes   []string
	approvalConfigID string
	promptCaps       promptCaps
	toolCalls        map[string]map[string]any
	toolCallOrder    []string
}

type Adapter struct {
	clients      map[*client]bool
	closeOnce    sync.Once
	closeErr     error
	config       Config
	mu           sync.RWMutex
	sessions     map[string]*ownedSession
	sshStarter   SSHStarter
	closed       bool
	opening      map[string]bool
	historyMu    sync.Mutex
	historyCache map[string]*cachedHistorySnapshot
}

func New(config Config) *Adapter {
	if config.AgentID == "" {
		config.AgentID = "local-grok"
	}
	if config.AgentName == "" {
		config.AgentName = "Grok Build"
	}
	return &Adapter{
		config:       config,
		sessions:     make(map[string]*ownedSession),
		clients:      make(map[*client]bool),
		opening:      make(map[string]bool),
		historyCache: make(map[string]*cachedHistorySnapshot),
	}
}

func (a *Adapter) Create(ctx context.Context, req core.Request) (core.Result, error) {
	rawCwd := ""
	if req.Fields != nil {
		if c, ok := req.Fields["cwd"].(string); ok && c != "" {
			rawCwd = c
		} else if w, ok := req.Fields["workspace"].(string); ok && w != "" {
			rawCwd = w
		}
	}
	workspace, err := a.workspace(rawCwd)
	if err != nil {
		return core.Result{}, err
	}

	initClient, err := a.startClient(ctx, workspace, nil)
	if err != nil {
		return core.Result{}, err
	}
	defer func() {
		if initClient != nil {
			_ = initClient.close()
		}
	}()

	initResp, err := initClient.request(ctx, "initialize", initializeParams())
	if err != nil {
		return core.Result{}, err
	}

	newResp, err := initClient.request(ctx, "session/new", map[string]any{
		"cwd":        workspace,
		"mcpServers": []any{},
	})
	if err != nil {
		return core.Result{}, err
	}

	sessionID, _ := newResp["sessionId"].(string)
	if sessionID == "" {
		return core.Result{}, fmt.Errorf("grok did not confirm a session ID")
	}

	_ = initClient.close()
	initClient = nil

	owned, err := a.openSession(ctx, sessionID, workspace, true)
	if err != nil {
		return core.Result{}, err
	}

	currModel := currentModel(initResp)
	if currModel != "" {
		owned.mu.Lock()
		if owned.model == "" {
			owned.model = currModel
		}
		owned.mu.Unlock()
	}

	owned.mu.Lock()
	res := core.Result{
		SessionID: sessionID,
		Status:    "idle",
		Payload: map[string]any{
			"session_id": sessionID,
			"status":     "idle",
			"agent_id":   a.config.AgentID,
			"model":      owned.model,
			"effort":     owned.effort,
		},
	}
	owned.mu.Unlock()
	return res, nil
}

func (a *Adapter) Spawn(ctx context.Context, req core.Request) (core.Result, error) {
	sessionID := req.SessionID
	if sessionID == "" && req.Fields != nil {
		if s, ok := req.Fields["session_id"].(string); ok {
			sessionID = s
		}
	}
	if sessionID == "" {
		return core.Result{}, fmt.Errorf("grok session ID is required")
	}

	rawCwd := ""
	if req.Fields != nil {
		if c, ok := req.Fields["cwd"].(string); ok && c != "" {
			rawCwd = c
		} else if w, ok := req.Fields["workspace"].(string); ok && w != "" {
			rawCwd = w
		}
	}
	if runtimeControlParams(req) {
		return a.controlSpawn(ctx, req)
	}

	workspace, err := a.workspace(rawCwd)
	if err != nil {
		return core.Result{}, err
	}

	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return core.Result{}, fmt.Errorf("grok adapter is closed")
	}
	if a.opening[sessionID] {
		a.mu.Unlock()
		return core.Result{}, fmt.Errorf("grok session attach is already in progress")
	}
	var dead *ownedSession
	if existing := a.sessions[sessionID]; existing != nil {
		if existing.control {
			a.mu.Unlock()
			return core.Result{}, fmt.Errorf("grok control session is not a native chat session")
		}
		existing.mu.Lock()
		failed := existing.failed || existing.closed || existing.status == "error"
		status := existing.status
		model := existing.model
		effort := existing.effort
		existing.mu.Unlock()
		if !failed {
			agentID := a.config.AgentID
			a.mu.Unlock()
			return core.Result{
				SessionID: sessionID,
				Status:    status,
				Payload: map[string]any{
					"session_id": sessionID,
					"status":     status,
					"agent_id":   agentID,
					"model":      model,
					"effort":     effort,
				},
			}, nil
		}
		dead = existing
	}
	a.opening[sessionID] = true
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.opening, sessionID)
		a.mu.Unlock()
	}()

	prevApprovalMode := ""
	if dead != nil {
		dead.mu.Lock()
		prevApprovalMode = dead.approvalMode
		dead.closed = true
		if dead.promptCancel != nil {
			dead.promptCancel()
			dead.promptCancel = nil
		}
		c := dead.client
		dead.mu.Unlock()
		if c != nil {
			if closeErr := c.close(); closeErr != nil && !c.transportExited() {
				return core.Result{}, fmt.Errorf("grok session %s cleanup is unconfirmed: %w", sessionID, closeErr)
			}
		}
		a.mu.Lock()
		if a.sessions[sessionID] == dead {
			delete(a.sessions, sessionID)
		}
		a.mu.Unlock()
		a.invalidateHistoryCache(sessionID)
	}

	owned, err := a.openSession(ctx, sessionID, workspace, true)
	if err != nil {
		return core.Result{}, err
	}
	if prevApprovalMode != "" && prevApprovalMode != "manual" {
		_, _ = a.handleApprovalSet(ctx, owned, sessionID, core.Request{
			SessionID: sessionID,
			Action:    "session.approval.set",
			Fields:    map[string]any{"mode": prevApprovalMode},
		})
	}

	owned.mu.Lock()
	res := core.Result{
		SessionID: sessionID,
		Status:    owned.status,
		Payload: map[string]any{
			"session_id": sessionID,
			"status":     owned.status,
			"agent_id":   a.config.AgentID,
			"model":      owned.model,
			"effort":     owned.effort,
		},
	}
	owned.mu.Unlock()
	return res, nil
}

func (a *Adapter) Command(ctx context.Context, req core.Request) (core.Result, error) {
	sessionID := req.SessionID
	if sessionID == "" && req.Fields != nil {
		if s, ok := req.Fields["session_id"].(string); ok {
			sessionID = s
		}
	}
	if sessionID == "" {
		return core.Result{}, fmt.Errorf("grok session ID is required")
	}

	action := req.Action
	if action == "" && req.Fields != nil {
		if act, ok := req.Fields["action"].(string); ok {
			action = act
		}
	}

	a.mu.RLock()
	owned := a.sessions[sessionID]
	a.mu.RUnlock()
	if owned == nil {
		if action == "session.delete" {
			return a.handleDelete(ctx, nil, sessionID)
		}
		return core.Result{}, fmt.Errorf("grok session is not daemon-owned")
	}
	owned.mu.Lock()
	unavailable := owned.failed || owned.closed
	owned.mu.Unlock()
	if unavailable && action != "session.close" && action != "session.delete" {
		return core.Result{}, fmt.Errorf("grok session transport is unavailable")
	}

	if owned.control {
		// Control bindings own no native conversation: only the read-only
		// model catalog is served; every native-session action is rejected
		// with zero native requests.
		return a.controlCommand(ctx, owned, sessionID, action)
	}

	switch action {
	case "session.send":
		return a.handleSend(owned, sessionID, req)
	case "session.interrupt":
		return a.handleInterrupt(owned, sessionID)
	case "session.models":
		owned.mu.Lock()
		items := make([]map[string]any, len(owned.models))
		copy(items, owned.models)
		status := owned.status
		owned.mu.Unlock()
		return core.Result{
			SessionID: sessionID,
			Status:    status,
			Payload:   map[string]any{"items": items},
		}, nil
	case "session.commands":
		owned.mu.Lock()
		items := make([]map[string]any, len(owned.commands))
		copy(items, owned.commands)
		status := owned.status
		owned.mu.Unlock()
		return core.Result{
			SessionID: sessionID,
			Status:    status,
			Payload:   map[string]any{"items": items},
		}, nil
	case "session.model.read":
		owned.mu.Lock()
		model, effort, status := owned.model, owned.effort, owned.status
		owned.mu.Unlock()
		return core.Result{
			SessionID: sessionID,
			Status:    status,
			Payload: map[string]any{
				"provider": "grok",
				"model":    model,
				"effort":   effort,
			},
		}, nil
	case "session.model.set":
		return a.handleModelSet(ctx, owned, sessionID, req)
	case "session.reasoning.set":
		return a.handleReasoningSet(ctx, owned, sessionID, req)
	case "session.approve":
		return a.handleApprove(owned, sessionID, req)
	case "session.approval.read":
		owned.mu.Lock()
		status := owned.status
		mode := owned.approvalMode
		if mode == "" {
			mode = "manual"
		}
		pendingList := make([]map[string]any, 0, len(owned.pendingApprovals))
		for id, p := range owned.pendingApprovals {
			pendingList = append(pendingList, map[string]any{
				"approval_id": id,
				"method":      p.method,
				"params":      p.params,
			})
		}
		owned.mu.Unlock()
		sort.Slice(pendingList, func(i, j int) bool {
			return fmt.Sprint(pendingList[i]["approval_id"]) < fmt.Sprint(pendingList[j]["approval_id"])
		})
		payload := map[string]any{
			"mode":    mode,
			"pending": pendingList,
		}
		if len(pendingList) > 0 {
			payload["params"] = pendingList[0]["params"]
		}
		return core.Result{SessionID: sessionID, Status: status, Payload: payload}, nil
	case "session.approval.set":
		return a.handleApprovalSet(ctx, owned, sessionID, req)
	case "session.delete":
		return a.handleDelete(ctx, owned, sessionID)
	case "session.move_workspace":
		return a.handleMoveWorkspace(ctx, owned, sessionID, req)
	case "session.history_page":
		return a.handleHistoryPage(ctx, owned, sessionID, req)
	case "session.close":
		owned.mu.Lock()
		wasFailed := owned.failed
		owned.closed = true
		if owned.promptCancel != nil {
			owned.promptCancel()
		}
		c := owned.client
		owned.mu.Unlock()
		if c != nil {
			if err := c.close(); err != nil && !(wasFailed && c.transportExited()) {
				owned.mu.Lock()
				owned.status = "error"
				owned.failed = true
				owned.lastError = err.Error()
				owned.mu.Unlock()
				return core.Result{}, err
			}
		}
		a.mu.Lock()
		if a.sessions[sessionID] == owned {
			delete(a.sessions, sessionID)
		}
		a.mu.Unlock()
		a.invalidateHistoryCache(sessionID)
		return core.Result{SessionID: sessionID, Status: "idle", Payload: map[string]any{"status": "idle", "closed": true}}, nil
	default:
		return core.Result{}, fmt.Errorf("grok runtime action is unsupported")
	}
}

func (a *Adapter) handleSend(owned *ownedSession, sessionID string, req core.Request) (core.Result, error) {
	owned.mu.Lock()
	defer owned.mu.Unlock()
	params, _ := req.Fields["params"].(map[string]any)
	if params["idle_only"] == true && (owned.status != "idle" || owned.promptRunning) {
		return core.Result{}, fmt.Errorf("queued send requires an idle session")
	}

	var promptStr string
	var hasPrompt bool
	if req.Fields != nil {
		if p, ok := req.Fields["prompt"].(string); ok {
			promptStr = p
			hasPrompt = true
		}
	}
	var rawAttachments []any
	if req.Fields != nil {
		if att, ok := req.Fields["attachments"].([]any); ok {
			rawAttachments = att
		}
	}

	if !hasPrompt && len(rawAttachments) == 0 {
		return core.Result{}, fmt.Errorf("grok prompt must be non-empty")
	}

	promptBlocks, err := buildPromptBlocks(promptStr, rawAttachments, owned.promptCaps)
	if err != nil {
		return core.Result{}, err
	}

	if owned.promptRunning {
		return core.Result{}, fmt.Errorf("grok session already has an active turn")
	}

	commandID := ""
	if req.Fields != nil {
		if cid, ok := req.Fields["command_id"].(string); ok {
			commandID = cid
		}
	}
	if commandID == "" {
		return core.Result{}, fmt.Errorf("grok command ID is required")
	}

	owned.status = "running"
	owned.promptRunning = true
	owned.activeCommandID = commandID
	owned.lastError = ""

	promptCtx, cancel := context.WithCancel(context.Background())
	owned.promptCancel = cancel

	go a.executePrompt(promptCtx, owned, sessionID, commandID, promptBlocks)

	return core.Result{
		SessionID: sessionID,
		Status:    "running",
		Payload:   map[string]any{"status": "running", "accepted": true},
	}, nil
}

func (a *Adapter) executePrompt(ctx context.Context, owned *ownedSession, sessionID, commandID string, promptBlocks []map[string]any) {
	result, err := owned.client.request(ctx, "session/prompt", map[string]any{
		"sessionId": sessionID,
		"prompt":    promptBlocks,
	})

	var status string
	var payload map[string]any

	if ctx.Err() != nil {
		status = "idle"
		payload = map[string]any{"command_id": commandID, "cancelled": true}
	} else if err != nil {
		status = "error"
		owned.mu.Lock()
		errMsg := owned.lastError
		owned.mu.Unlock()
		if errMsg == "" {
			errMsg = err.Error()
		}
		if len(errMsg) > 1000 {
			errMsg = errMsg[:1000]
		}
		payload = map[string]any{"command_id": commandID, "error": errMsg}
	} else {
		status = "idle"
		payload = map[string]any{"command_id": commandID, "result": result}
		if result["stopReason"] == "cancelled" {
			payload["cancelled"] = true
		}
	}

	owned.client.queueEvent(func() {
		owned.mu.Lock()
		if owned.closed || owned.failed {
			owned.mu.Unlock()
			return
		}
		owned.status = status
		owned.promptRunning = false
		owned.activeCommandID = ""
		cancel := owned.promptCancel
		owned.promptCancel = nil
		owned.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		a.invalidateHistoryCache(sessionID)
		completedPayload := map[string]any{"agent_id": a.config.AgentID}
		for k, v := range payload {
			completedPayload[k] = v
		}
		if a.config.Emit != nil {
			if err := a.config.Emit(sessionID, "grok.completed", completedPayload, status); err != nil {
				owned.client.fail(err)
			}
		}
	})
}

func (a *Adapter) handleInterrupt(owned *ownedSession, sessionID string) (core.Result, error) {
	if err := owned.client.send(map[string]any{"jsonrpc": "2.0", "method": "session/cancel", "params": map[string]any{"sessionId": sessionID}}); err != nil {
		return core.Result{}, err
	}
	// ACP cancellation is a notification, not an acknowledgement of termination.
	// Only the pending prompt's native response may clear the running lease.
	owned.mu.Lock()
	status := owned.status
	owned.mu.Unlock()
	return core.Result{SessionID: sessionID, Status: status, Payload: map[string]any{"status": status, "interrupted": true}}, nil
}

func (a *Adapter) handleModelSet(ctx context.Context, owned *ownedSession, sessionID string, req core.Request) (core.Result, error) {
	var model string
	if req.Fields != nil {
		model, _ = req.Fields["model"].(string)
	}
	if model == "" {
		return core.Result{}, fmt.Errorf("grok model is unavailable")
	}

	owned.mu.Lock()
	available := false
	for _, m := range owned.models {
		if m["model"] == model {
			available = true
			break
		}
	}
	owned.mu.Unlock()

	if !available {
		return core.Result{}, fmt.Errorf("grok model is unavailable")
	}

	_, err := owned.client.request(ctx, "session/set_model", map[string]any{
		"sessionId": sessionID,
		"modelId":   model,
	})
	if err != nil {
		return core.Result{}, err
	}

	owned.mu.Lock()
	owned.model = model
	status := owned.status
	owned.mu.Unlock()

	return core.Result{
		SessionID: sessionID,
		Status:    status,
		Payload: map[string]any{
			"provider": "grok",
			"model":    model,
		},
	}, nil
}

func (a *Adapter) handleReasoningSet(ctx context.Context, owned *ownedSession, sessionID string, req core.Request) (core.Result, error) {
	var effort string
	if req.Fields != nil {
		effort, _ = req.Fields["effort"].(string)
	}
	if effort == "" {
		return core.Result{}, fmt.Errorf("grok reasoning effort is unavailable")
	}

	owned.mu.Lock()
	var choices []string
	for _, m := range owned.models {
		if m["model"] == owned.model {
			if effList, ok := m["efforts"].([]string); ok {
				choices = effList
			}
			break
		}
	}
	owned.mu.Unlock()

	valid := false
	for _, ch := range choices {
		if ch == effort {
			valid = true
			break
		}
	}
	if !valid {
		return core.Result{}, fmt.Errorf("grok reasoning effort is unavailable")
	}

	_, err := owned.client.request(ctx, "session/set_config_option", map[string]any{
		"sessionId": sessionID,
		"configId":  "reasoning_effort",
		"value":     effort,
	})
	if err != nil {
		return core.Result{}, err
	}

	owned.mu.Lock()
	owned.effort = effort
	status := owned.status
	owned.mu.Unlock()

	return core.Result{
		SessionID: sessionID,
		Status:    status,
		Payload:   map[string]any{"effort": effort},
	}, nil
}

func (a *Adapter) handleApprove(owned *ownedSession, sessionID string, req core.Request) (core.Result, error) {
	var approvalID, decision string
	var permissions map[string]any
	cancelled := false
	if req.Fields != nil {
		approvalID, _ = req.Fields["approval_id"].(string)
		decision, _ = req.Fields["decision"].(string)
		permissions, _ = req.Fields["permissions"].(map[string]any)
		if c, ok := req.Fields["cancelled"].(bool); ok {
			cancelled = c
		}
	}

	if approvalID == "" || (decision != "accept" && decision != "decline") {
		return core.Result{}, fmt.Errorf("grok approval is invalid")
	}

	owned.mu.Lock()
	record, ok := owned.pendingApprovals[approvalID]
	if !ok {
		owned.mu.Unlock()
		return core.Result{}, fmt.Errorf("grok approval is not pending for this session")
	}
	kind := record.method
	nativeID := record.nativeID
	nativeParams := record.params

	var result map[string]any
	if kind == "session/request_permission" {
		if cancelled {
			result = map[string]any{
				"outcome": map[string]any{
					"outcome": "cancelled",
				},
			}
		} else if decision == "accept" {
			optID := findOptionID(nativeParams, "allow_once", "allow")
			if optID == "" {
				owned.mu.Unlock()
				return core.Result{}, fmt.Errorf("grok permission approval has no matching allow option")
			}
			result = map[string]any{
				"outcome": map[string]any{
					"outcome":  "selected",
					"optionId": optID,
				},
			}
		} else { // decline
			optID := findOptionID(nativeParams, "reject_once", "reject")
			if optID != "" {
				result = map[string]any{
					"outcome": map[string]any{
						"outcome":  "selected",
						"optionId": optID,
					},
				}
			} else {
				result = map[string]any{
					"outcome": map[string]any{
						"outcome": "cancelled",
					},
				}
			}
		}
	} else if kind == "item/permissions/requestApproval" {
		perms := map[string]any{}
		if decision == "accept" {
			if permissions == nil {
				owned.mu.Unlock()
				return core.Result{}, fmt.Errorf("permission approval requires explicit granted permissions")
			}
			perms = permissions
		}
		result = map[string]any{"permissions": perms, "scope": "turn"}
	} else {
		result = map[string]any{"decision": decision}
	}

	if err := owned.client.send(map[string]any{"id": nativeID, "result": result}); err != nil {
		owned.mu.Unlock()
		return core.Result{}, err
	}
	delete(owned.pendingApprovals, approvalID)
	delete(owned.approvalKinds, approvalID)
	if len(owned.pendingApprovals) == 0 {
		if owned.promptRunning {
			owned.status = "running"
		} else {
			owned.status = "idle"
		}
	}
	status := owned.status
	owned.mu.Unlock()

	if a.config.Emit != nil {
		_ = a.config.Emit(sessionID, "grok.approval_resolved", map[string]any{
			"agent_id":    a.config.AgentID,
			"approval_id": approvalID,
			"decision":    decision,
		}, status)
	}

	return core.Result{
		SessionID: sessionID,
		Status:    status,
		Payload:   map[string]any{"status": status, "accepted": true},
	}, nil
}

func grokToACPMode(mode string, available []string) string {
	candidates := map[string][]string{
		"manual":      {"default", "ask", "manual", "plan"},
		"auto":        {"auto", "accept-edits", "acceptEdits"},
		"full_access": {"full_access", "bypassPermissions", "bypass", "yolo", "auto"},
	}[mode]
	for _, want := range candidates {
		for _, avail := range available {
			if strings.EqualFold(avail, want) {
				return avail
			}
		}
	}
	if mode == "manual" {
		return "default"
	}
	return "auto"
}

func grokFromACPMode(acpMode string) string {
	switch strings.ToLower(strings.TrimSpace(acpMode)) {
	case "default", "ask", "manual", "plan":
		return "manual"
	case "auto", "accept-edits", "acceptedits":
		return "auto"
	case "full_access", "bypasspermissions", "bypass", "yolo":
		return "full_access"
	default:
		return ""
	}
}

func isUnsupportedModeRPCError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "-32601") ||
		strings.Contains(msg, "method not found") ||
		strings.Contains(msg, "not implemented") ||
		strings.Contains(msg, "unsupported") ||
		strings.Contains(msg, "unknown mode") ||
		strings.Contains(msg, "invalid mode") ||
		strings.Contains(msg, "unknown config")
}

func autoApprovalResult(mode, method string, params map[string]any) (map[string]any, bool) {
	if mode != "full_access" && mode != "auto" {
		return nil, false
	}
	if mode == "auto" {
		toolCall, _ := params["toolCall"].(map[string]any)
		if toolCall == nil {
			toolCall, _ = params["tool_call"].(map[string]any)
		}
		if toolCall == nil {
			return nil, false
		}
		kind := strings.ToLower(strings.TrimSpace(fmt.Sprint(toolCall["kind"])))
		switch kind {
		case "read", "search", "edit", "fetch", "think", "other":
		default:
			return nil, false
		}
	}
	switch method {
	case "session/request_permission":
		optID := findOptionID(params, "allow_once", "allow")
		if optID == "" && mode == "full_access" {
			optID = findOptionID(params, "allow_always", "")
		}
		if optID == "" {
			return nil, false
		}
		return map[string]any{
			"outcome": map[string]any{
				"outcome":  "selected",
				"optionId": optID,
			},
		}, true
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
		return map[string]any{"decision": "accept"}, true
	case "item/permissions/requestApproval":
		if mode != "full_access" {
			return nil, false
		}
		perms, _ := params["permissions"].(map[string]any)
		if perms == nil {
			return nil, false
		}
		return map[string]any{"permissions": perms, "scope": "turn"}, true
	default:
		return nil, false
	}
}

func (a *Adapter) handleApprovalSet(ctx context.Context, owned *ownedSession, sessionID string, req core.Request) (core.Result, error) {
	mode, _ := req.Fields["mode"].(string)
	if mode != "manual" && mode != "auto" && mode != "full_access" {
		return core.Result{}, fmt.Errorf("grok approval mode is invalid")
	}

	owned.mu.Lock()
	c := owned.client
	availModes := append([]string(nil), owned.availableModes...)
	configID := owned.approvalConfigID
	owned.mu.Unlock()

	if c != nil {
		var rpcErr error
		if configID != "" {
			_, rpcErr = c.request(ctx, "session/set_config_option", map[string]any{
				"sessionId": sessionID,
				"configId":  configID,
				"value":     grokToACPMode(mode, availModes),
			})
		} else {
			_, rpcErr = c.request(ctx, "session/set_mode", map[string]any{
				"sessionId": sessionID,
				"modeId":    grokToACPMode(mode, availModes),
			})
		}
		if rpcErr != nil && !isUnsupportedModeRPCError(rpcErr) {
			return core.Result{}, rpcErr
		}
	}

	type resolvedPending struct {
		approvalID string
		nativeID   any
		result     map[string]any
	}
	var toResolve []resolvedPending

	owned.mu.Lock()
	owned.approvalMode = mode
	if mode == "full_access" && len(owned.pendingApprovals) > 0 {
		for id, rec := range owned.pendingApprovals {
			if rec == nil {
				continue
			}
			if res, ok := autoApprovalResult(mode, rec.method, rec.params); ok {
				toResolve = append(toResolve, resolvedPending{
					approvalID: id,
					nativeID:   rec.nativeID,
					result:     res,
				})
			}
		}
	}
	status := owned.status
	owned.mu.Unlock()

	if len(toResolve) > 0 && c != nil {
		for _, item := range toResolve {
			if err := c.send(map[string]any{"jsonrpc": "2.0", "id": item.nativeID, "result": item.result}); err != nil {
				return core.Result{}, err
			}
			owned.mu.Lock()
			delete(owned.pendingApprovals, item.approvalID)
			delete(owned.approvalKinds, item.approvalID)
			if len(owned.pendingApprovals) == 0 && owned.status == "waiting_approval" {
				if owned.promptRunning {
					owned.status = "running"
				} else {
					owned.status = "idle"
				}
			}
			status = owned.status
			owned.mu.Unlock()
			if a.config.Emit != nil {
				_ = a.config.Emit(sessionID, "grok.approval_resolved", map[string]any{
					"agent_id":    a.config.AgentID,
					"session_id":  sessionID,
					"approval_id": item.approvalID,
					"decision":    "accept",
				}, status)
			}
		}
	}

	return core.Result{SessionID: sessionID, Status: status, Payload: map[string]any{"mode": mode}}, nil
}

func findOptionID(params map[string]any, preferredKind, fallbackKind string) string {
	rawOpts, _ := params["options"].([]any)
	fallbackID := ""
	for _, optVal := range rawOpts {
		opt, ok := optVal.(map[string]any)
		if !ok {
			continue
		}
		optID, _ := opt["optionId"].(string)
		if optID == "" {
			continue
		}
		kind, _ := opt["kind"].(string)
		if kind == preferredKind {
			return optID
		}
		if fallbackID == "" && fallbackKind != "" && kind == fallbackKind {
			fallbackID = optID
		}
	}
	return fallbackID
}

func (a *Adapter) openSession(ctx context.Context, sessionID, workspace string, load bool) (*ownedSession, error) {
	return a.openSessionMode(ctx, sessionID, workspace, load, false)
}

// openSessionMode is the shared transport opener. control marks a control-only
// binding: it owns a real initialized ACP transport but never creates, loads,
// or prompts a native conversation, and it is registered only after the
// initialize handshake has been confirmed.
func (a *Adapter) openSessionMode(ctx context.Context, sessionID, workspace string, load, control bool) (*ownedSession, error) {
	owned := &ownedSession{
		sessionID:        sessionID,
		workspace:        workspace,
		status:           "idle",
		control:          control,
		pendingApprovals: make(map[string]*pendingApproval),
		approvalKinds:    make(map[string]string),
		toolCalls:        make(map[string]map[string]any),
	}

	onNotif := func(frame map[string]any) {
		a.handleFrameNotification(owned, sessionID, frame)
	}

	client, err := a.startClient(ctx, workspace, onNotif, func(err error) func() { return a.failSession(owned, err) })
	if err != nil {
		return nil, err
	}
	owned.client = client

	initResp, err := client.request(ctx, "initialize", initializeParams())
	if err != nil {
		client.close()
		return nil, err
	}

	var loadedResp map[string]any
	if load {
		loadedResp, err = client.request(ctx, "session/load", map[string]any{
			"sessionId":  sessionID,
			"cwd":        workspace,
			"mcpServers": []any{},
		})
		if err != nil {
			client.close()
			return nil, err
		}
		if sid, _ := loadedResp["sessionId"].(string); sid != "" && sid != sessionID {
			client.close()
			return nil, fmt.Errorf("grok loaded a different session")
		}
	}

	promptCaps := parsePromptCaps(initResp)
	models := parseModels(initResp)
	defaultMod := currentModel(initResp)
	model, effort := parseLoadedSettings(loadedResp, defaultMod)
	availModes, approvalConfigID, loadedMode := parseApprovalModes(loadedResp)
	initialCommands := parseCommandsFromSetup(initResp, loadedResp)

	// Resolve model by matching model ID or label
	for _, m := range models {
		if model == m["model"] || model == m["label"] {
			if modStr, ok := m["model"].(string); ok {
				model = modStr
			}
			break
		}
	}

	owned.mu.Lock()
	owned.promptCaps = promptCaps
	owned.models = models
	owned.model = model
	owned.effort = effort
	owned.availableModes = availModes
	owned.approvalConfigID = approvalConfigID
	if loadedMode != "" && owned.approvalMode == "" {
		owned.approvalMode = loadedMode
	}
	if len(initialCommands) > 0 {
		owned.commands = initialCommands
	}
	owned.registered = true
	owned.mu.Unlock()

	a.mu.Lock()
	a.sessions[sessionID] = owned
	a.mu.Unlock()

	if err := nativeprocess.ReportOwner(a.config.Emit, sessionID, "idle", clientPID(owned.client)); err != nil {
		owned.client.close()
		a.mu.Lock()
		delete(a.sessions, sessionID)
		a.mu.Unlock()
		return nil, err
	}

	return owned, nil
}

func clientPID(c *client) int {
	if c == nil || c.command == nil || c.command.Process == nil {
		return 0
	}
	return c.command.Process.Pid
}

func (s *ownedSession) mergeToolCallUpdateLocked(update map[string]any) {
	if update == nil {
		return
	}
	toolCallID, _ := update["toolCallId"].(string)
	if toolCallID == "" {
		toolCallID, _ = update["id"].(string)
	}
	if toolCallID == "" {
		return
	}
	if s.toolCalls == nil {
		s.toolCalls = make(map[string]map[string]any)
	}
	cached, exists := s.toolCalls[toolCallID]
	if !exists {
		if len(s.toolCallOrder) >= maxCachedToolCalls {
			evict := s.toolCallOrder[0]
			s.toolCallOrder = s.toolCallOrder[1:]
			delete(s.toolCalls, evict)
		}
		cached = make(map[string]any, 6)
		s.toolCalls[toolCallID] = cached
		s.toolCallOrder = append(s.toolCallOrder, toolCallID)
	}

	// Preserve non-empty fields from incoming frame into cache, and backfill
	// omitted fields on incremental tool_call_update frames so downstream
	// projection never loses rawInput/command/title/kind/locations.
	for _, field := range []string{"title", "kind", "rawInput", "locations"} {
		val, present := update[field]
		isEmpty := !present || val == nil
		if !isEmpty {
			if str, ok := val.(string); ok && str == "" {
				isEmpty = true
			}
		}
		if !isEmpty {
			cached[field] = val
		} else if prev, hasPrev := cached[field]; hasPrev && prev != nil {
			update[field] = prev
		}
	}
	if meta, ok := update["_meta"].(map[string]any); ok && meta != nil {
		if xTool, ok := meta["x.ai/tool"].(map[string]any); ok && xTool != nil {
			cached["x.ai/tool"] = xTool
		} else if prevTool, ok := cached["x.ai/tool"].(map[string]any); ok && prevTool != nil {
			meta["x.ai/tool"] = prevTool
		}
	} else if prevTool, ok := cached["x.ai/tool"].(map[string]any); ok && prevTool != nil {
		update["_meta"] = map[string]any{"x.ai/tool": prevTool}
	}
}

func (a *Adapter) handleFrameNotification(owned *ownedSession, sessionID string, frame map[string]any) {
	annotateGrokIdentity(sessionID, frame)
	method, _ := frame["method"].(string)
	params, _ := frame["params"].(map[string]any)
	if sid, _ := params["sessionId"].(string); sid != "" && sid != sessionID {
		return
	}
	if sid, _ := params["threadId"].(string); sid != "" && sid != sessionID {
		return
	}
	owned.mu.Lock()
	if owned.closed || owned.failed {
		owned.mu.Unlock()
		return
	}
	nativeID, hasID := frame["id"]
	_, isApproval := approvalMethods[method]
	var autoResp map[string]any
	status := ""
	if hasID && isApproval {
		if res, ok := autoApprovalResult(owned.approvalMode, method, params); ok && owned.client != nil {
			autoResp = res
		} else {
			approvalID := "grok:" + nativeRequestID(nativeID)
			if owned.pendingApprovals == nil {
				owned.pendingApprovals = make(map[string]*pendingApproval)
			}
			if owned.approvalKinds == nil {
				owned.approvalKinds = make(map[string]string)
			}
			owned.pendingApprovals[approvalID] = &pendingApproval{
				nativeID:   nativeID,
				method:     method,
				params:     params,
				approvalID: approvalID,
			}
			owned.approvalKinds[approvalID] = method
			owned.status = "waiting_approval"
			status = owned.status
		}
	}
	update, _ := params["update"].(map[string]any)
	if update != nil {
		switch update["sessionUpdate"] {
		case "tool_call", "tool_call_update":
			owned.mergeToolCallUpdateLocked(update)
		case "available_commands_update":
			owned.commands = parseCommands(update)
		case "config_option_update":
			if optID, ok := update["configId"].(string); ok {
				if optID == "model" {
					if v, ok := update["value"].(string); ok && v != "" {
						owned.model = v
					}
				} else if optID == "reasoning_effort" {
					if v, ok := update["value"].(string); ok && v != "" {
						owned.effort = v
					}
				} else if owned.approvalConfigID != "" && optID == owned.approvalConfigID {
					if v, ok := update["value"].(string); ok && v != "" {
						if mapped := grokFromACPMode(v); mapped != "" && !(owned.approvalMode == "full_access" && mapped == "auto") {
							owned.approvalMode = mapped
						}
					}
				}
			}
		case "current_mode_update", "model_changed":
			if m, ok := update["model_id"].(string); ok && m != "" {
				owned.model = m
			}
			if e, ok := update["reasoning_effort"].(string); ok && e != "" {
				owned.effort = e
			}
			if cm, ok := update["currentModeId"].(string); ok && cm != "" {
				if mapped := grokFromACPMode(cm); mapped != "" && !(owned.approvalMode == "full_access" && mapped == "auto") {
					owned.approvalMode = mapped
				}
			}
		case "retry_state":
			if update["type"] == "failed" {
				if msg, ok := update["message"].(string); ok {
					owned.lastError = msg
				}
			}
		}
	}
	c := owned.client
	owned.mu.Unlock()

	if autoResp != nil && c != nil {
		if err := c.send(map[string]any{"jsonrpc": "2.0", "id": nativeID, "result": autoResp}); err != nil {
			c.fail(err)
		}
		return
	}
	if hasID && !isApproval {
		if err := c.send(map[string]any{"jsonrpc": "2.0", "id": nativeID, "error": map[string]any{"code": -32601, "message": "server request is not implemented by this runtime"}}); err != nil {
			c.fail(err)
			return
		}
	}
	if a.config.Emit != nil {
		if err := a.config.Emit(sessionID, "grok.notification", map[string]any{"agent_id": a.config.AgentID, "frame": frame}, status); err != nil {
			if c != nil {
				c.fail(err)
			}
		}
	}
}

func (a *Adapter) startClient(ctx context.Context, workspace string, onNotification func(map[string]any), onFailure ...func(error) func()) (*client, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a.mu.RLock()
	if a.closed {
		a.mu.RUnlock()
		return nil, fmt.Errorf("grok adapter is closed")
	}
	a.mu.RUnlock()

	executable := a.config.Executable
	args := a.config.Arguments
	if len(args) == 0 {
		args = []string{"agent", "stdio"}
	}

	if a.sshStarter != nil {
		spec := ssh.CommandSpec{
			Executable: executable,
			Args:       args,
			Dir:        workspace,
		}
		// Close retires the owned transport independently of this request.
		sess, err := a.sshStarter(context.WithoutCancel(ctx), spec)
		if err != nil {
			return nil, err
		}
		c := newClient(nil, sess.Stdin(), onNotification)
		c.processDone = make(chan struct{})
		c.sshClose = sess.Close
		c.stderrFn = func() string { return strings.TrimSpace(string(sess.Stderr())) }
		if len(onFailure) > 0 {
			c.onFailure = onFailure[0]
		}
		c.onClosed = func() {
			_ = sess.Close()
			a.mu.Lock()
			delete(a.clients, c)
			a.mu.Unlock()
		}
		go c.readLoop(sess.Stdout())
		go func() {
			exitStatus, waitErr := sess.Wait()
			if waitErr == nil && !exitStatus.ConfirmedRemoteExit {
				// A transport that reports no error must still confirm the
				// remote exit; otherwise cleanup stays explicitly unconfirmed.
				waitErr = fmt.Errorf("grok remote process exit was not confirmed")
			}
			c.mu.Lock()
			c.cleanupErr = waitErr
			closed := c.closed
			c.mu.Unlock()
			close(c.processDone)
			if !closed {
				exitErr := fmt.Errorf("grok remote SSH process exited (confirmed=%v, code=%d)", exitStatus.ConfirmedRemoteExit, exitStatus.ExitCode)
				if waitErr != nil {
					exitErr = fmt.Errorf("grok remote SSH process exited (confirmed=%v, code=%d): %w", exitStatus.ConfirmedRemoteExit, exitStatus.ExitCode, waitErr)
				}
				c.fail(exitErr)
			}
		}()
		a.mu.Lock()
		if a.closed {
			a.mu.Unlock()
			return nil, errors.Join(fmt.Errorf("grok adapter closed during startup"), c.close())
		}
		a.clients[c] = true
		a.mu.Unlock()
		return c, nil
	}

	cmd := exec.Command(executable, args...)
	cmd.Dir = workspace
	cmd.Env = nativeprocess.NativeEnvironment()

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, err
	}

	owner, err := nativeprocess.StartOwnedCommand(cmd)
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		return nil, err
	}

	c := newClient(cmd, stdin, onNotification)
	c.owner = owner
	c.processDone = make(chan struct{})
	if len(onFailure) > 0 {
		c.onFailure = onFailure[0]
	}
	c.onClosed = func() { a.mu.Lock(); delete(a.clients, c); a.mu.Unlock() }
	go c.drainStderr(stderr)
	go c.readLoop(stdout)
	go func() {
		err := owner.WaitAndClose(cmd)
		exitCode := -1
		if cmd.ProcessState != nil {
			exitCode = cmd.ProcessState.ExitCode()
		}
		c.mu.Lock()
		c.cleanupErr = err
		closed := c.closed
		c.mu.Unlock()
		close(c.processDone)
		if !closed {
			exitErr := fmt.Errorf("grok native process exited (code=%d)", exitCode)
			if err != nil {
				exitErr = fmt.Errorf("grok native process exited (code=%d): %w", exitCode, err)
			}
			c.fail(exitErr)
		}
	}()
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return nil, errors.Join(fmt.Errorf("grok adapter closed during startup"), c.close())
	}
	a.clients[c] = true
	a.mu.Unlock()
	return c, nil
}

func (a *Adapter) Close() error {
	a.closeOnce.Do(func() {
		a.mu.Lock()
		a.closed = true
		clients := make(map[*client]bool, len(a.clients))
		for c := range a.clients {
			clients[c] = true
		}
		sessions := a.sessions
		a.mu.Unlock()
		for _, s := range sessions {
			s.mu.Lock()
			s.closed = true
			if s.promptCancel != nil {
				s.promptCancel()
			}
			c := s.client
			s.mu.Unlock()
			if c != nil {
				clients[c] = true
			}
		}
		for c := range clients {
			a.closeErr = errors.Join(a.closeErr, c.close())
		}
		a.historyMu.Lock()
		a.historyCache = make(map[string]*cachedHistorySnapshot)
		a.historyMu.Unlock()
	})
	return a.closeErr
}

func (a *Adapter) Snapshot() map[string]core.Result {
	a.mu.RLock()
	defer a.mu.RUnlock()
	res := make(map[string]core.Result, len(a.sessions))
	for sid, s := range a.sessions {
		s.mu.Lock()
		payload := map[string]any{
			"session_id": sid,
			"status":     s.status,
			"model":      s.model,
			"effort":     s.effort,
			"workspace":  s.workspace,
			"agent_id":   a.config.AgentID,
		}
		if s.control {
			// Control bindings stay identifiable and re-bindable after an
			// App restart: the snapshot carries the same metadata as spawn.
			for key, value := range a.controlPayload(sid, a.config.AgentID, s.status) {
				payload[key] = value
			}
		}
		res[sid] = core.Result{SessionID: sid, Status: s.status, Payload: payload}
		s.mu.Unlock()
	}
	return res
}

func (a *Adapter) workspace(raw string) (string, error) {
	if a.sshStarter != nil {
		if raw == "" || !strings.HasPrefix(raw, "/") {
			if strings.HasPrefix(a.config.Workspace, "/") {
				raw = a.config.Workspace
			} else {
				raw = "/"
			}
		}
		if raw == "" || strings.ContainsRune(raw, 0) || !strings.HasPrefix(raw, "/") {
			return "", fmt.Errorf("remote grok workspace must be an absolute POSIX path")
		}
		clean := path.Clean(raw)
		if !a.allowedRemote(clean) {
			return "", fmt.Errorf("grok workspace is not allowlisted")
		}
		return clean, nil
	}
	if raw == "" {
		raw = a.config.Workspace
	}
	if raw == "" {
		raw = "."
	}
	workspace, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(workspace)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("grok workspace is invalid")
	}
	workspace, err = filepath.EvalSymlinks(workspace)
	if err != nil {
		return "", err
	}
	if !a.allowed(workspace) {
		return "", fmt.Errorf("grok workspace is not allowlisted")
	}
	return workspace, nil
}

func (a *Adapter) allowedRemote(dir string) bool {
	if len(a.config.Allowed) == 0 {
		return true
	}
	for _, root := range a.config.Allowed {
		cleanRoot := path.Clean(root)
		if cleanRoot == "/" || dir == cleanRoot || strings.HasPrefix(dir, cleanRoot+"/") {
			return true
		}
	}
	return false
}

func (a *Adapter) allowed(workspace string) bool {
	if len(a.config.Allowed) == 0 {
		return true
	}
	for _, root := range a.config.Allowed {
		absolute, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		absolute, err = filepath.EvalSymlinks(absolute)
		if err != nil {
			continue
		}
		candidate := workspace
		if platform.GOOS == "windows" {
			candidate, absolute = strings.ToLower(candidate), strings.ToLower(absolute)
		}
		relative, err := filepath.Rel(absolute, candidate)
		if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(os.PathSeparator)) && !filepath.IsAbs(relative) {
			return true
		}
	}
	return false
}

func initializeParams() map[string]any {
	return map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
	}
}

func currentModel(initialized map[string]any) string {
	meta, _ := initialized["_meta"].(map[string]any)
	if meta == nil {
		return ""
	}
	state, _ := meta["modelState"].(map[string]any)
	if state == nil {
		return ""
	}
	model, _ := state["currentModelId"].(string)
	return model
}

func parseModels(initialized map[string]any) []map[string]any {
	meta, _ := initialized["_meta"].(map[string]any)
	if meta == nil {
		return nil
	}
	state, _ := meta["modelState"].(map[string]any)
	if state == nil {
		return nil
	}
	rows, _ := state["availableModels"].([]any)
	result := make([]map[string]any, 0, len(rows))
	for _, rowVal := range rows {
		row, ok := rowVal.(map[string]any)
		if !ok {
			continue
		}
		modelID, ok := row["modelId"].(string)
		if !ok || modelID == "" {
			continue
		}
		name, _ := row["name"].(string)
		if name == "" {
			name = modelID
		}
		var efforts []string
		rowMeta, _ := row["_meta"].(map[string]any)
		if rowMeta != nil {
			reasoningEfforts, _ := rowMeta["reasoningEfforts"].([]any)
			for _, effVal := range reasoningEfforts {
				eff, isMap := effVal.(map[string]any)
				if isMap {
					if v, hasV := eff["value"].(string); hasV && v != "" {
						efforts = append(efforts, v)
					}
				}
			}
		}
		result = append(result, map[string]any{
			"provider": "grok",
			"model":    modelID,
			"label":    name,
			"efforts":  efforts,
		})
	}
	return result
}

func parseLoadedSettings(loaded map[string]any, defaultModel string) (string, string) {
	if loaded == nil {
		return defaultModel, ""
	}
	values := make(map[string]any)
	if options, ok := loaded["configOptions"].([]any); ok {
		for _, optVal := range options {
			if opt, ok := optVal.(map[string]any); ok {
				if id, ok := opt["id"].(string); ok {
					values[id] = opt["currentValue"]
				}
			}
		}
	}
	var loadedModel string
	if models, ok := loaded["models"].(map[string]any); ok {
		loadedModel, _ = models["currentModelId"].(string)
	}

	model := defaultModel
	if mVal, ok := values["model"].(string); ok && mVal != "" {
		model = mVal
	} else if loadedModel != "" {
		model = loadedModel
	}

	effort, _ := values["reasoning_effort"].(string)
	return model, effort
}

func parseCommands(update map[string]any) []map[string]any {
	rows, _ := update["availableCommands"].([]any)
	if rows == nil {
		rows, _ = update["available_commands"].([]any)
	}
	result := make([]map[string]any, 0, len(rows))
	for _, rowVal := range rows {
		row, ok := rowVal.(map[string]any)
		if !ok {
			continue
		}
		name, _ := row["name"].(string)
		if name == "" {
			continue
		}
		desc, _ := row["description"].(string)
		var hint string
		if inputSpec, ok := row["input"].(map[string]any); ok {
			hint, _ = inputSpec["hint"].(string)
		}
		cmdMap := map[string]any{
			"name":        strings.TrimPrefix(name, "/"),
			"description": desc,
		}
		if hint != "" {
			cmdMap["input_hint"] = hint
		} else {
			cmdMap["input_hint"] = nil
		}
		result = append(result, cmdMap)
	}
	return result
}

func parseApprovalModes(loaded map[string]any) (available []string, configID string, current string) {
	if loaded == nil {
		return nil, "", ""
	}
	if modesObj, ok := loaded["modes"].(map[string]any); ok {
		if rawList, ok := modesObj["availableModes"].([]any); ok {
			for _, item := range rawList {
				if m, ok := item.(map[string]any); ok {
					if id, _ := m["id"].(string); id != "" {
						available = append(available, id)
					} else if id, _ := m["modeId"].(string); id != "" {
						available = append(available, id)
					}
				} else if s, ok := item.(string); ok && s != "" {
					available = append(available, s)
				}
			}
		}
		if curID, _ := modesObj["currentModeId"].(string); curID != "" {
			current = grokFromACPMode(curID)
		}
	}
	if options, ok := loaded["configOptions"].([]any); ok {
		for _, optVal := range options {
			opt, ok := optVal.(map[string]any)
			if !ok {
				continue
			}
			id, _ := opt["id"].(string)
			switch id {
			case "approval_mode", "permission_mode", "mode":
				configID = id
				if cur, _ := opt["currentValue"].(string); cur != "" && current == "" {
					current = grokFromACPMode(cur)
				}
				if vals, ok := opt["options"].([]any); ok && len(available) == 0 {
					for _, v := range vals {
						if vm, ok := v.(map[string]any); ok {
							if s, _ := vm["value"].(string); s != "" {
								available = append(available, s)
							}
						} else if s, ok := v.(string); ok && s != "" {
							available = append(available, s)
						}
					}
				}
			}
		}
	}
	return available, configID, current
}

func toInt(v any) int {
	switch val := v.(type) {
	case int:
		return val
	case int64:
		return int(val)
	case float64:
		return int(val)
	case json.Number:
		if i, err := val.Int64(); err == nil {
			return int(i)
		}
		if f, err := val.Float64(); err == nil {
			return int(f)
		}
		return 0
	default:
		return 0
	}
}

func nativeRequestID(value any) string {
	switch number := value.(type) {
	case json.Number:
		return number.String()
	case float64:
		if number == float64(int64(number)) {
			return fmt.Sprintf("%d", int64(number))
		}
	}
	return fmt.Sprint(value)
}

func buildPromptBlocks(prompt string, rawAttachments []any, caps promptCaps) ([]map[string]any, error) {
	promptBlocks := make([]map[string]any, 0)
	if prompt != "" {
		promptBlocks = append(promptBlocks, map[string]any{"type": "text", "text": prompt})
	}
	for _, attVal := range rawAttachments {
		att, ok := attVal.(map[string]any)
		if !ok {
			continue
		}
		name, _ := att["name"].(string)
		if name == "" {
			name = "attachment"
		}
		mediaType, _ := att["media_type"].(string)
		contentBase64, _ := att["content_base64"].(string)

		if strings.HasPrefix(mediaType, "image/") {
			if !caps.image {
				return nil, fmt.Errorf("grok runtime does not support image prompt capabilities")
			}
			if contentBase64 != "" {
				promptBlocks = append(promptBlocks, map[string]any{
					"type":     "image",
					"data":     contentBase64,
					"mimeType": mediaType,
				})
			}
			continue
		}

		var textContent string
		if t, ok := att["text"].(string); ok && t != "" {
			textContent = t
		} else if contentBase64 != "" {
			decoded, err := base64.StdEncoding.DecodeString(contentBase64)
			if err != nil {
				return nil, fmt.Errorf("invalid base64 in attachment %s: %w", name, err)
			}
			if utf8.Valid(decoded) {
				textContent = string(decoded)
			} else {
				return nil, fmt.Errorf("grok runtime does not support binary non-text attachment %s (%s)", name, mediaType)
			}
		}

		if textContent != "" {
			promptBlocks = append(promptBlocks, map[string]any{
				"type": "text",
				"text": strings.TrimSpace(fmt.Sprintf("\n\n[Attachment: %s]\n%s", name, textContent)),
			})
		}
	}
	if len(promptBlocks) == 0 {
		promptBlocks = append(promptBlocks, map[string]any{"type": "text", "text": ""})
	}
	return promptBlocks, nil
}

func (a *Adapter) handleDelete(ctx context.Context, owned *ownedSession, sessionID string) (core.Result, error) {
	if err := ctx.Err(); err != nil {
		return core.Result{}, err
	}
	if strings.HasPrefix(sessionID, "-") || strings.ContainsRune(sessionID, 0) {
		return core.Result{}, fmt.Errorf("invalid Grok session ID for deletion")
	}
	if owned != nil {
		owned.mu.Lock()
		busy := owned.status == "running" || owned.status == "waiting_approval"
		owned.mu.Unlock()
		if busy {
			return core.Result{}, fmt.Errorf("Grok session is active")
		}
	}

	executable := a.config.Executable
	if executable == "" {
		executable = "grok"
	}
	args := []string{"sessions", "delete", sessionID}

	if a.sshStarter != nil {
		spec := ssh.CommandSpec{
			Executable: executable,
			Args:       args,
			Dir:        a.config.Workspace,
		}
		sess, err := a.sshStarter(ctx, spec)
		if err != nil {
			return core.Result{}, fmt.Errorf("remote grok session delete failed: %w", err)
		}
		exitStatus, waitErr := sess.Wait()
		cleanupErr := sess.Close()
		if waitErr != nil || cleanupErr != nil || !exitStatus.ConfirmedRemoteExit || exitStatus.ExitCode != 0 {
			return core.Result{}, fmt.Errorf("remote Grok deletion unconfirmed (exit %d, confirmed %t): %v", exitStatus.ExitCode, exitStatus.ConfirmedRemoteExit, errors.Join(waitErr, cleanupErr))
		}
	} else {
		cmd := exec.CommandContext(ctx, executable, args...)
		cmd.Dir = a.config.Workspace
		cmd.Env = nativeprocess.NativeEnvironment()
		cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
		owner, err := nativeprocess.StartOwnedCommand(cmd)
		if err != nil {
			return core.Result{}, fmt.Errorf("start Grok native deletion: %w", err)
		}
		waitErr := cmd.Wait()
		cleanupErr := owner.Close()
		if err := errors.Join(waitErr, cleanupErr); err != nil {
			return core.Result{}, fmt.Errorf("Grok native deletion failed: %w", err)
		}
	}
	if owned != nil {
		owned.mu.Lock()
		c := owned.client
		owned.mu.Unlock()
		if c != nil {
			if err := c.close(); err != nil {
				return core.Result{}, fmt.Errorf("native Grok deleted but binding cleanup failed: %w", err)
			}
		}
		owned.mu.Lock()
		owned.closed = true
		owned.mu.Unlock()
		a.mu.Lock()
		delete(a.sessions, sessionID)
		a.mu.Unlock()
	}
	a.invalidateHistoryCache(sessionID)

	return core.Result{
		SessionID: sessionID,
		Status:    "idle",
		Payload: map[string]any{
			"deleted": sessionID,
			"status":  "idle",
		},
	}, nil
}

func (a *Adapter) invalidateHistoryCache(sessionID string) {
	if sessionID == "" {
		return
	}
	a.historyMu.Lock()
	delete(a.historyCache, sessionID)
	a.historyMu.Unlock()
}

func (a *Adapter) getCachedHistory(sessionID, workspace string) ([]map[string]any, bool) {
	a.historyMu.Lock()
	defer a.historyMu.Unlock()
	entry, ok := a.historyCache[sessionID]
	if !ok || entry == nil {
		return nil, false
	}
	if entry.workspace != workspace || time.Since(entry.fetchedAt) > historyCacheTTL {
		delete(a.historyCache, sessionID)
		return nil, false
	}
	out := make([]map[string]any, len(entry.items))
	copy(out, entry.items)
	return out, true
}

func (a *Adapter) putCachedHistory(sessionID, workspace string, items []map[string]any) {
	a.historyMu.Lock()
	defer a.historyMu.Unlock()
	if a.historyCache == nil {
		a.historyCache = make(map[string]*cachedHistorySnapshot)
	}
	if len(a.historyCache) >= maxHistoryCacheSuites {
		var oldestKey string
		var oldestTime time.Time
		for k, v := range a.historyCache {
			if oldestKey == "" || v.fetchedAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.fetchedAt
			}
		}
		if oldestKey != "" {
			delete(a.historyCache, oldestKey)
		}
	}
	copied := make([]map[string]any, len(items))
	copy(copied, items)
	a.historyCache[sessionID] = &cachedHistorySnapshot{
		items:     copied,
		fetchedAt: time.Now(),
		workspace: workspace,
	}
}

func (a *Adapter) handleHistoryPage(ctx context.Context, owned *ownedSession, sessionID string, req core.Request) (core.Result, error) {
	limit := 0
	switch value := req.Fields["limit"].(type) {
	case int:
		limit = value
	case float64:
		if value == float64(int(value)) {
			limit = int(value)
		}
	}
	if limit < 1 || limit > 200 {
		return core.Result{}, fmt.Errorf("history limit must be between 1 and 200")
	}

	before, ok := req.Fields["before"].(string)
	if val, present := req.Fields["before"]; present && val != nil && !ok {
		return core.Result{}, fmt.Errorf("invalid history cursor")
	}
	if len(before) > 512 {
		return core.Result{}, fmt.Errorf("invalid history cursor")
	}

	workspace := a.config.Workspace
	if owned != nil {
		owned.mu.Lock()
		if owned.workspace != "" {
			workspace = owned.workspace
		}
		owned.mu.Unlock()
	}
	ws, err := a.workspace(workspace)
	if err != nil {
		return core.Result{}, err
	}

	var all []map[string]any
	cacheHit := false
	if before != "" {
		if cached, ok := a.getCachedHistory(sessionID, ws); ok {
			all = cached
			cacheHit = true
		}
	}

	if !cacheHit {
		var mu sync.Mutex
		replayedItems := make([]map[string]any, 0)
		onNotification := func(frame map[string]any) {
			params, _ := frame["params"].(map[string]any)
			if params == nil {
				return
			}
			if sid, _ := params["sessionId"].(string); sid != "" && sid != sessionID {
				return
			}
			if item := grokReplayItem(sessionID, frame); item != nil {
				mu.Lock()
				merged := false
				for _, existing := range replayedItems {
					if existing["id"] == item["id"] {
						mergeGrokReplayItem(existing, item)
						merged = true
						break
					}
				}
				if !merged {
					replayedItems = append(replayedItems, item)
				}
				mu.Unlock()
			}
		}

		tempClient, err := a.startClient(ctx, ws, onNotification)
		if err != nil {
			return core.Result{}, err
		}
		defer tempClient.close()

		_, err = tempClient.request(ctx, "initialize", initializeParams())
		if err != nil {
			return core.Result{}, err
		}

		loadResp, err := tempClient.request(ctx, "session/load", map[string]any{
			"sessionId":  sessionID,
			"cwd":        ws,
			"mcpServers": []any{},
		})
		if err != nil {
			return core.Result{}, err
		}

		if err := tempClient.drainEvents(ctx); err != nil {
			return core.Result{}, err
		}
		mu.Lock()
		if rawItems, ok := loadResp["items"].([]any); ok && len(rawItems) > 0 {
			replayedItems = nil
			for i, rVal := range rawItems {
				if rMap, ok := rVal.(map[string]any); ok {
					replayedItems = append(replayedItems, normalizeHistoryItem(rMap, i))
				}
			}
		} else if rawMessages, ok := loadResp["messages"].([]any); ok && len(rawMessages) > 0 {
			replayedItems = nil
			for i, rVal := range rawMessages {
				if rMap, ok := rVal.(map[string]any); ok {
					replayedItems = append(replayedItems, normalizeHistoryItem(rMap, i))
				}
			}
		}
		all = make([]map[string]any, len(replayedItems))
		copy(all, replayedItems)
		mu.Unlock()
		a.putCachedHistory(sessionID, ws, all)
	}

	startIndex := len(all)
	if before != "" {
		if strings.HasPrefix(before, "grok:") {
			rawToken := strings.TrimPrefix(before, "grok:")
			decodedBytes, dErr := base64.RawURLEncoding.DecodeString(rawToken)
			if dErr == nil {
				var cur struct {
					Session string `json:"session"`
					Index   int    `json:"index"`
					ItemID  string `json:"item_id"`
				}
				if json.Unmarshal(decodedBytes, &cur) == nil && cur.Session == sessionID {
					if cur.Index >= 0 && cur.Index <= len(all) {
						startIndex = cur.Index
					} else {
						for i, it := range all {
							if fmt.Sprint(it["id"]) == cur.ItemID {
								startIndex = i
								break
							}
						}
					}
				}
			}
		}
	}

	from := startIndex - limit
	if from < 0 {
		from = 0
	}
	paged := all[from:startIndex]
	var nextCursor any
	hasMore := from > 0
	if hasMore {
		curObj := map[string]any{
			"session": sessionID,
			"index":   from,
			"item_id": fmt.Sprint(all[from]["id"]),
		}
		rawCur, _ := json.Marshal(curObj)
		nextCursor = "grok:" + base64.RawURLEncoding.EncodeToString(rawCur)
	}

	items := make([]any, len(paged))
	for i := range paged {
		items[i] = paged[i]
	}

	return core.Result{
		SessionID: sessionID,
		Status:    "idle",
		Payload: map[string]any{
			"items":       items,
			"next_cursor": nextCursor,
			"has_more":    hasMore,
		},
	}, nil
}

func normalizeHistoryItem(raw map[string]any, seq int) map[string]any {
	item := make(map[string]any, len(raw)+2)
	for k, v := range raw {
		item[k] = v
	}
	meta, _ := item["_meta"].(map[string]any)
	if meta == nil {
		meta = make(map[string]any)
	} else {
		newMeta := make(map[string]any, len(meta)+1)
		for k, v := range meta {
			newMeta[k] = v
		}
		meta = newMeta
	}
	item["_meta"] = meta

	var idStr string
	if itemID, ok := meta["astrorderItemId"].(string); ok && itemID != "" {
		idStr = itemID
	} else if evID, ok := meta["eventId"].(string); ok && evID != "" {
		idStr = evID
		meta["astrorderItemId"] = idStr
	} else if rawID, hasID := item["id"]; hasID && rawID != nil && fmt.Sprint(rawID) != "" {
		idStr = fmt.Sprint(rawID)
		meta["astrorderItemId"] = idStr
	} else {
		idStr = fmt.Sprintf("grok-item-%d", seq+1)
		meta["astrorderItemId"] = idStr
	}
	item["id"] = idStr

	if _, hasCreatedAt := item["created_at"]; !hasCreatedAt {
		if ms, ok := parseGrokTimestampMs(meta["agentTimestampMs"]); ok {
			item["created_at"] = time.UnixMilli(ms).UTC().Format(time.RFC3339Nano)
		}
	}
	if _, hasRole := item["role"]; !hasRole {
		if t, ok := item["type"].(string); ok && t != "" {
			item["role"] = t
		} else {
			item["role"] = "assistant"
		}
	}
	return item
}

func parsePromptCaps(initResp map[string]any) promptCaps {
	res, ok := initResp["result"].(map[string]any)
	if !ok {
		res = initResp
	}
	agentCaps, _ := res["agentCapabilities"].(map[string]any)
	if agentCaps == nil {
		return promptCaps{}
	}
	pCaps, _ := agentCaps["promptCapabilities"].(map[string]any)
	if pCaps == nil {
		return promptCaps{}
	}
	img, _ := pCaps["image"].(bool)
	aud, _ := pCaps["audio"].(bool)
	ctx, _ := pCaps["embeddedContext"].(bool)
	return promptCaps{image: img, audio: aud, embeddedContext: ctx}
}

func parseCommandsFromSetup(initResp, loadedResp map[string]any) []map[string]any {
	if loadedResp != nil {
		if cmds := parseCommands(loadedResp); len(cmds) > 0 {
			return cmds
		}
		if meta, _ := loadedResp["_meta"].(map[string]any); meta != nil {
			if cmds := parseCommands(meta); len(cmds) > 0 {
				return cmds
			}
		}
	}
	if initResp != nil {
		res, ok := initResp["result"].(map[string]any)
		if !ok {
			res = initResp
		}
		if cmds := parseCommands(res); len(cmds) > 0 {
			return cmds
		}
		if meta, _ := res["_meta"].(map[string]any); meta != nil {
			if cmds := parseCommands(meta); len(cmds) > 0 {
				return cmds
			}
		}
	}
	return nil
}
