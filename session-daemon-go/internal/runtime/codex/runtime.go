package codex

import (
	nativeprocess "astrorder.dev/session-daemon/internal/process"
	"astrorder.dev/session-daemon/internal/transport/ssh"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	platform "runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

var approvalMethods = map[string]struct{}{
	"item/commandExecution/requestApproval": {},
	"item/fileChange/requestApproval":       {},
	"item/permissions/requestApproval":      {},
	"item/tool/requestUserInput":            {},
}

type Notification struct {
	CommandID  string
	SessionID  string
	Method     string
	ApprovalID string
	RequestID  any
	Decision   string
	TurnID     string
	Tool       map[string]any
	Status     string
	Frame      map[string]any
}

type Config struct {
	Environment     []string
	Executable      string
	Arguments       []string
	Workspace       string
	Allowed         []string
	AgentID         string
	AgentName       string
	ConnectionID    string
	OnNotification  func(Notification)
	OnNotifications func([]Notification)
}

type Request struct {
	ParentSessionID string
	Title           string
	Params          map[string]any
	Cwd             string
	Env             []string
	SessionID       string
}

type Command struct {
	CommandID      string
	Input          []map[string]any
	Options        map[string]any
	DefaultOptions map[string]any
	Action         string
	SessionID      string
	TurnID         string
	Text           string
	ApprovalID     string
	Decision       string
	Permissions    map[string]any
}

type Result struct {
	Native    map[string]any
	SessionID string
	TurnID    string
	Status    string
	Accepted  bool
	Completed bool
}

type pendingRequest struct {
	response chan map[string]any
	err      chan error
}

type approvalResolution struct {
	decision  string
	commandID string
}

type trackedToolItem struct {
	turnID    string
	commandID string
	tool      map[string]any
}

type Runtime struct {
	config Config

	mu                sync.Mutex
	writeMu           sync.Mutex
	approvalMu        sync.Mutex
	transportFailed   bool
	command           *exec.Cmd
	sshSession        SSHSession
	sshStarter        SSHStarter
	stdin             io.WriteCloser
	pending           map[int]pendingRequest
	pendingHooks      map[string]bool
	pendingApprovals  map[string]any
	inputQuestions    map[string]map[string]bool
	approvalKinds     map[string]string
	resolvedApprovals map[string]approvalResolution
	itemTools         map[string]trackedToolItem
	activeTurnOptions map[string]any
	turnChanged       chan struct{}
	notifications     chan Notification
	done              chan struct{}
	eventDone         chan struct{}
	processDone       chan struct{}
	exitConfirmed     bool
	nextID            int
	sessionID         string
	activeTurnID      string
	turnRevision      uint64
	freshEmpty        bool // native thread/start proved empty, before any history mutation
	emptyRevision     uint64
	completedTurns    map[string]string
	starting          bool
	status            string
	closed            bool
	initialized       map[string]any
	pendingCommandID  string
	turnCommands      map[string]string
}

func New(config Config) *Runtime {
	r := &Runtime{
		config: config, pending: map[int]pendingRequest{},
		completedTurns:    map[string]string{},
		turnCommands:      map[string]string{},
		pendingApprovals:  map[string]any{},
		resolvedApprovals: map[string]approvalResolution{},
		itemTools:         map[string]trackedToolItem{},
		turnChanged:       make(chan struct{}),
		nextID:            1, status: "idle",
		inputQuestions: map[string]map[string]bool{},
		approvalKinds:  map[string]string{}, notifications: make(chan Notification, 256), done: make(chan struct{}), eventDone: make(chan struct{}),
	}
	go r.dispatchNotifications()
	return r
}

func (runtime *Runtime) signalTurnChangedLocked() {
	if runtime.turnChanged != nil {
		close(runtime.turnChanged)
	}
	runtime.turnChanged = make(chan struct{})
}

func (runtime *Runtime) LocalPID() int {
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	if runtime.sshSession != nil || runtime.command == nil || runtime.command.Process == nil {
		return 0
	}
	return runtime.command.Process.Pid
}

const maxNotificationDispatchBatch = 64

func (runtime *Runtime) dispatchNotifications() {
	defer close(runtime.eventDone)
	for {
		select {
		case first := <-runtime.notifications:
			if runtime.config.OnNotifications != nil {
				batch := make([]Notification, 1, maxNotificationDispatchBatch)
				batch[0] = first
				closed := first.Method == "runtime/closed"
			drain:
				for !closed && len(batch) < maxNotificationDispatchBatch {
					select {
					case next := <-runtime.notifications:
						batch = append(batch, next)
						if next.Method == "runtime/closed" {
							closed = true
						}
					default:
						break drain
					}
				}
				runtime.config.OnNotifications(batch)
				if closed {
					return
				}
				continue
			}
			if runtime.config.OnNotification != nil {
				runtime.config.OnNotification(first)
			}
			if first.Method == "runtime/closed" {
				return
			}
		case <-runtime.done:
			return
		}
	}
}

func (runtime *Runtime) Create(ctx context.Context, request Request) (Result, error) {
	workspace, err := runtime.workspace(request.Cwd)
	if err != nil {
		return Result{}, err
	}
	if err := runtime.start(ctx, workspace, request.Env); err != nil {
		return Result{}, err
	}
	params := map[string]any{
		"cwd": workspace, "ephemeral": false, "persistExtendedHistory": true,
	}
	for k, v := range request.Params {
		params[k] = v
	}
	ephemeral, _ := params["ephemeral"].(bool)
	method := "thread/start"
	params["persistExtendedHistory"] = !ephemeral
	if request.ParentSessionID != "" {
		method = "thread/fork"
		params["threadId"] = request.ParentSessionID
		params["excludeTurns"] = true
		delete(params, "persistExtendedHistory")
		if !ephemeral {
			params["deferGoalContinuation"] = true
		}
	}
	response, err := runtime.request(ctx, method, params)
	if err != nil {
		runtime.Close()
		return Result{}, err
	}
	sessionID := threadID(response)
	if sessionID == "" {
		runtime.Close()
		return Result{}, fmt.Errorf("codex did not return a thread id")
	}
	runtime.setSession(sessionID, "idle")
	if method == "thread/start" {
		thread, _ := response["thread"].(map[string]any)
		turns, ok := thread["turns"].([]any)
		runtime.mu.Lock()
		runtime.freshEmpty = thread["id"] == sessionID && ok && len(turns) == 0
		runtime.emptyRevision++
		runtime.mu.Unlock()
	}
	if request.Title != "" && !ephemeral {
		if _, err := runtime.request(ctx, "thread/name/set", map[string]any{"threadId": sessionID, "name": request.Title}); err != nil {
			runtime.Close()
			return Result{}, err
		}
		verified, err := runtime.request(ctx, "thread/read", map[string]any{"threadId": sessionID, "includeTurns": false})
		thread, _ := verified["thread"].(map[string]any)
		if err != nil || thread["id"] != sessionID || thread["name"] != request.Title {
			runtime.Close()
			return Result{}, fmt.Errorf("Codex title was not confirmed by native state")
		}
		response["thread"] = thread
	}
	return Result{SessionID: sessionID, Status: runtime.Status(), Native: response}, nil
}

func (runtime *Runtime) Resume(ctx context.Context, request Request) (Result, error) {
	if request.SessionID == "" || len(request.SessionID) > 256 {
		return Result{}, fmt.Errorf("codex session id is invalid")
	}
	workspace, err := runtime.workspace(request.Cwd)
	if err != nil {
		return Result{}, err
	}
	if err := runtime.start(ctx, workspace, request.Env); err != nil {
		return Result{}, err
	}
	response, err := runtime.request(ctx, "thread/resume", map[string]any{
		"threadId": request.SessionID, "excludeTurns": true, "cwd": workspace,
	})
	if err != nil {
		runtime.Close()
		return Result{}, err
	}
	if threadID(response) != request.SessionID {
		runtime.Close()
		return Result{}, fmt.Errorf("codex did not confirm the resumed thread id")
	}
	runtime.setSession(request.SessionID, "idle")
	runtime.refreshGoal(ctx, request.SessionID)
	return Result{SessionID: request.SessionID, Status: "idle", Native: response}, nil
}

func (runtime *Runtime) start(ctx context.Context, workspace string, environment []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	runtime.mu.Lock()
	if runtime.command != nil || runtime.sshSession != nil || runtime.starting || runtime.closed {
		runtime.mu.Unlock()
		return fmt.Errorf("codex runtime already owns a transport")
	}
	runtime.starting = true
	runtime.mu.Unlock()
	defer func() {
		runtime.mu.Lock()
		runtime.starting = false
		runtime.mu.Unlock()
	}()
	arguments := append([]string(nil), runtime.config.Arguments...)
	if len(arguments) == 0 {
		arguments = []string{"app-server", "--listen", "stdio://"}
	}
	for _, argument := range arguments {
		if argument == "app-server" {
			// Astrorder can answer native questions in ordinary chat as well as
			// Plan mode. Experimental API negotiation alone does not enable this.
			arguments = append(arguments, "--enable", "default_mode_request_user_input")
			break
		}
	}

	if runtime.sshStarter != nil {
		spec := ssh.CommandSpec{
			Executable: runtime.config.Executable,
			Args:       arguments,
			Dir:        workspace,
		}
		// The adapter owns transport lifetime; request cancellation only ends RPC waits.
		sess, err := runtime.sshStarter(context.WithoutCancel(ctx), spec)
		if err != nil {
			return err
		}
		runtime.mu.Lock()
		if runtime.closed {
			runtime.mu.Unlock()
			_ = sess.Close()
			return fmt.Errorf("codex runtime closed during startup")
		}
		runtime.sshSession, runtime.stdin, runtime.closed = sess, sess.Stdin(), false
		runtime.processDone = make(chan struct{})
		runtime.mu.Unlock()
		go runtime.readLoop(sess.Stdout())
		go func() {
			exit, _ := sess.Wait()
			runtime.finishProcess(exit.ConfirmedRemoteExit && !exit.LocalKilled)
		}()
	} else {
		command := exec.Command(runtime.config.Executable, arguments...)
		command.Dir = workspace
		var execDirEnv []string
		if dir := filepath.Dir(runtime.config.Executable); filepath.IsAbs(runtime.config.Executable) && dir != "" && dir != "." {
			execDirEnv = []string{"PATH=" + dir}
		}
		command.Env = nativeprocess.NativeEnvironment(execDirEnv, runtime.config.Environment, environment)
		stdin, err := command.StdinPipe()
		if err != nil {
			return err
		}
		stdout, err := command.StdoutPipe()
		if err != nil {
			return err
		}
		if err := command.Start(); err != nil {
			return err
		}
		runtime.mu.Lock()
		if runtime.closed {
			runtime.mu.Unlock()
			_ = command.Process.Kill()
			_ = command.Wait()
			return fmt.Errorf("codex runtime closed during startup")
		}
		runtime.command, runtime.stdin, runtime.closed = command, stdin, false
		runtime.processDone = make(chan struct{})
		runtime.mu.Unlock()
		go func() {
			runtime.readLoop(stdout)
			_ = command.Wait()
			runtime.finishProcess(true)
		}()
	}
	initialized, err := runtime.request(ctx, "initialize", map[string]any{
		"clientInfo":   clientInfo(),
		"capabilities": map[string]any{"experimentalApi": true},
	})
	if err != nil {
		runtime.Close()
		return err
	}
	runtime.mu.Lock()
	runtime.initialized = initialized
	runtime.mu.Unlock()
	if err := runtime.notify("initialized", map[string]any{}); err != nil {
		runtime.Close()
		return err
	}
	return nil
}

func (runtime *Runtime) Command(ctx context.Context, command Command) (Result, error) {
	if err := runtime.requireSession(command.SessionID); err != nil {
		return Result{}, err
	}
	switch command.Action {
	case "session.send":
		if len(command.Input) == 0 && command.Text == "" {
			return Result{}, fmt.Errorf("codex prompt must be non-empty")
		}
		inputs := command.Input
		if len(inputs) == 0 {
			inputs = []map[string]any{{"type": "text", "text": command.Text}}
		}
		runtime.mu.Lock()
		activeTurn := runtime.activeTurnID
		activeOpts := cloneMap(runtime.activeTurnOptions)
		idleOnly := command.Options["idle_only"] == true
		if idleOnly && (runtime.status != "idle" || activeTurn != "") {
			runtime.mu.Unlock()
			return Result{}, fmt.Errorf("queued send requires an idle session")
		}
		runtime.mu.Unlock()
		if activeTurn != "" {
			if conflicts := conflictingSteerOptions(command.Options, command.DefaultOptions, activeOpts); len(conflicts) > 0 {
				return Result{}, fmt.Errorf("codex implicit steer cannot apply turn options (%s) while a turn is active; wait for idle or use queued send", strings.Join(conflicts, ", "))
			}
			command.Input = inputs
			command.TurnID = activeTurn
			return runtime.steer(ctx, command)
		}
		params := map[string]any{"threadId": command.SessionID, "input": inputs}
		effectiveOpts := map[string]any{}
		for key, value := range command.DefaultOptions {
			if key != "idle_only" {
				params[key] = value
				effectiveOpts[key] = cloneAny(value)
			}
		}
		for key, value := range command.Options {
			if key != "idle_only" {
				params[key] = value
				effectiveOpts[key] = cloneAny(value)
			}
		}
		runtime.mu.Lock()
		runtime.pendingCommandID = command.CommandID
		runtime.mu.Unlock()
		defer func() { runtime.mu.Lock(); runtime.pendingCommandID = ""; runtime.mu.Unlock() }()
		response, err := runtime.request(ctx, "turn/start", params)
		if err != nil {
			return Result{}, err
		}
		turn, _ := response["turn"].(map[string]any)
		turnID, _ := turn["id"].(string)
		if turnID == "" {
			return Result{}, fmt.Errorf("codex did not return a turn id")
		}
		runtime.mu.Lock()
		if command.CommandID != "" && runtime.completedTurns[turnID] == "" {
			runtime.turnCommands[turnID] = command.CommandID
		}
		status := runtime.completedTurns[turnID]
		if status == "" {
			status = "running"
			runtime.activeTurnID = turnID
			runtime.activeTurnOptions = effectiveOpts
			runtime.signalTurnChangedLocked()
			if len(runtime.pendingApprovals) > 0 || len(runtime.pendingHooks) > 0 {
				status = "waiting_approval"
			}
		}
		runtime.status = status
		runtime.mu.Unlock()
		return Result{SessionID: command.SessionID, TurnID: turnID, Status: status, Accepted: true}, nil
	case "session.steer":
		return runtime.steer(ctx, command)
	case "session.interrupt":
		turnID := command.TurnID
		if turnID == "" {
			runtime.mu.Lock()
			turnID = runtime.activeTurnID
			runtime.mu.Unlock()
		}
		if turnID == "" {
			return Result{}, fmt.Errorf("codex interrupt requires a turn id")
		}
		if _, err := runtime.request(ctx, "turn/interrupt", map[string]any{"threadId": command.SessionID, "turnId": turnID}); err != nil {
			return Result{}, err
		}
		runtime.setStatus("idle")
		return Result{SessionID: command.SessionID, TurnID: turnID, Status: "idle", Accepted: true}, nil
	case "session.approve":
		return runtime.approve(command)
	case "session.delete":
		runtime.mu.Lock()
		active := runtime.status == "running" || runtime.status == "waiting_approval"
		runtime.mu.Unlock()
		if active {
			return Result{}, fmt.Errorf("codex session is active")
		}
		if _, err := runtime.request(ctx, "thread/delete", map[string]any{"threadId": command.SessionID}); err != nil {
			return Result{}, err
		}
		runtime.setSession("", "idle")
		return Result{SessionID: command.SessionID, Status: "idle", Accepted: true}, nil
	default:
		return Result{}, fmt.Errorf("codex action is unsupported")
	}
}

func (runtime *Runtime) approve(command Command) (Result, error) {
	runtime.approvalMu.Lock()
	defer runtime.approvalMu.Unlock()
	if command.ApprovalID == "" || (command.Decision != "accept" && command.Decision != "decline") {
		return Result{}, fmt.Errorf("codex approval is invalid")
	}
	runtime.mu.Lock()
	nativeID, ok := runtime.pendingApprovals[command.ApprovalID]
	kind := runtime.approvalKinds[command.ApprovalID]
	questionIDs := runtime.inputQuestions[command.ApprovalID]
	runtime.mu.Unlock()
	if !ok {
		return Result{}, fmt.Errorf("codex approval is not pending for this session")
	}
	result := map[string]any{"decision": command.Decision}
	if kind == "item/tool/requestUserInput" {
		if command.Decision == "decline" {
			result = map[string]any{"answers": map[string]any{}}
		} else {
			answers, ok := command.Options["answers"].(map[string]any)
			if !ok {
				return Result{}, fmt.Errorf("user input requires explicit answers")
			}
			if len(answers) != 0 && len(answers) != len(questionIDs) {
				return Result{}, fmt.Errorf("answer every native question or skip")
			}
			for id, value := range answers {
				if !questionIDs[id] {
					return Result{}, fmt.Errorf("unknown native question identity")
				}
				answer, ok := value.(map[string]any)
				if id == "" || !ok {
					return Result{}, fmt.Errorf("invalid user input answer")
				}
				values, ok := answer["answers"].([]any)
				if !ok {
					return Result{}, fmt.Errorf("invalid user input answers")
				}
				for _, value := range values {
					if _, ok := value.(string); !ok {
						return Result{}, fmt.Errorf("invalid user input text")
					}
				}
			}
			result = map[string]any{"answers": answers}
		}
	} else if command.Options != nil {
		return Result{}, fmt.Errorf("user input cannot answer an execution approval")
	}
	if kind == "item/permissions/requestApproval" {
		permissions := map[string]any{}
		if command.Decision == "accept" {
			if command.Permissions == nil {
				return Result{}, fmt.Errorf("permission approval requires explicit granted permissions")
			}
			permissions = command.Permissions
		}
		result = map[string]any{"permissions": permissions, "scope": "turn"}
	}
	// Record the approval resolution BEFORE writing the JSON-RPC response so the
	// reader goroutine cannot race ahead on serverRequest/resolved and miss the
	// mapped decision / command_id.
	runtime.mu.Lock()
	if runtime.resolvedApprovals == nil {
		runtime.resolvedApprovals = map[string]approvalResolution{}
	}
	if len(runtime.resolvedApprovals) >= 64 {
		runtime.resolvedApprovals = map[string]approvalResolution{}
	}
	prevResolution, hadPrevResolution := runtime.resolvedApprovals[command.ApprovalID]
	runtime.resolvedApprovals[command.ApprovalID] = approvalResolution{
		decision:  command.Decision,
		commandID: command.CommandID,
	}
	runtime.mu.Unlock()

	if err := runtime.send(map[string]any{"id": nativeID, "result": result}); err != nil {
		runtime.mu.Lock()
		if hadPrevResolution {
			runtime.resolvedApprovals[command.ApprovalID] = prevResolution
		} else {
			delete(runtime.resolvedApprovals, command.ApprovalID)
		}
		runtime.mu.Unlock()
		return Result{}, err
	}
	runtime.mu.Lock()
	delete(runtime.pendingApprovals, command.ApprovalID)
	delete(runtime.approvalKinds, command.ApprovalID)
	delete(runtime.inputQuestions, command.ApprovalID)
	runtime.mu.Unlock()
	// Native serverRequest/resolved confirms the state transition.
	return Result{SessionID: command.SessionID, Status: "waiting_approval", Accepted: true}, nil
}

func (runtime *Runtime) workspace(raw string) (string, error) {
	if runtime.sshStarter != nil {
		if raw == "" || !strings.HasPrefix(raw, "/") {
			if strings.HasPrefix(runtime.config.Workspace, "/") {
				raw = runtime.config.Workspace
			} else {
				raw = "/"
			}
		}
		if raw == "" || strings.ContainsRune(raw, 0) || !strings.HasPrefix(raw, "/") {
			return "", fmt.Errorf("remote codex workspace must be an absolute POSIX path")
		}
		clean := path.Clean(raw)
		if !runtime.allowedRemote(clean) {
			return "", fmt.Errorf("codex workspace is outside the allowlist: %s not in %v", clean, runtime.config.Allowed)
		}
		return clean, nil
	}
	if raw == "" {
		raw = runtime.config.Workspace
	}
	workspace, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(workspace)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("codex workspace is invalid")
	}
	workspace, err = filepath.EvalSymlinks(workspace)
	if err != nil {
		return "", err
	}
	if !runtime.allowed(workspace) {
		return "", fmt.Errorf("codex workspace is outside the allowlist")
	}
	return workspace, nil
}

func (runtime *Runtime) allowedRemote(dir string) bool {
	if len(runtime.config.Allowed) == 0 {
		return true
	}
	for _, root := range runtime.config.Allowed {
		cleanRoot := path.Clean(root)
		if cleanRoot == "/" {
			return true
		}
		if dir == cleanRoot || strings.HasPrefix(dir, cleanRoot+"/") {
			return true
		}
	}
	return false
}

func (runtime *Runtime) requireSession(sessionID string) error {
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	if sessionID == "" || sessionID != runtime.sessionID {
		return fmt.Errorf("codex session is not owned by this runtime")
	}
	return nil
}

func (runtime *Runtime) setSession(sessionID, status string) {
	runtime.mu.Lock()
	runtime.sessionID = sessionID
	if runtime.closed || runtime.transportFailed {
		runtime.status = "error"
	} else if len(runtime.pendingApprovals) > 0 || len(runtime.pendingHooks) > 0 {
		runtime.status = "waiting_approval"
	} else if runtime.activeTurnID != "" {
		runtime.status = "running"
	} else {
		runtime.status = status
	}
	runtime.mu.Unlock()
}

func (runtime *Runtime) Status() string {
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	if runtime.closed || runtime.transportFailed {
		return "error"
	}
	return runtime.status
}

func (runtime *Runtime) setStatus(status string) {
	runtime.mu.Lock()
	if runtime.closed || runtime.transportFailed {
		status = "error"
	}
	runtime.status = status
	runtime.mu.Unlock()
}

func (runtime *Runtime) allowed(workspace string) bool {
	for _, root := range runtime.config.Allowed {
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

func (runtime *Runtime) request(ctx context.Context, method string, params map[string]any) (map[string]any, error) {
	runtime.mu.Lock()
	if runtime.closed || runtime.transportFailed || runtime.stdin == nil {
		runtime.mu.Unlock()
		return nil, fmt.Errorf("codex runtime is closed")
	}
	switch method {
	case "turn/start", "turn/steer", "review/start", "thread/compact/start", "thread/rollback", "thread/goal/set":
		// Retire before sending: a missing reply may still mean native committed.
		runtime.freshEmpty = false
		runtime.emptyRevision++
	}
	id := runtime.nextID
	runtime.nextID++
	waiter := pendingRequest{response: make(chan map[string]any, 1), err: make(chan error, 1)}
	runtime.pending[id] = waiter
	runtime.mu.Unlock()
	err := runtime.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		runtime.removePending(id)
		return nil, err
	}
	select {
	case response := <-waiter.response:
		return response, nil
	case err := <-waiter.err:
		return nil, err
	case <-ctx.Done():
		runtime.removePending(id)
		return nil, ctx.Err()
	}
}

func (runtime *Runtime) removePending(id int) {
	runtime.mu.Lock()
	delete(runtime.pending, id)
	runtime.mu.Unlock()
}

func (runtime *Runtime) readLoop(stdout io.Reader) {
	decoder := newFrameDecoder(stdout)
	for {
		var frame map[string]any
		if err := decoder.Decode(&frame); err != nil {
			runtime.failTransport(err)
			return
		}
		if method, ok := frame["method"].(string); ok {
			runtime.handleNotification(method, frame)
			continue
		}
		idValue, ok := frame["id"].(json.Number)
		if !ok {
			continue
		}
		parsed, err := idValue.Int64()
		if err != nil || parsed <= 0 || int64(int(parsed)) != parsed {
			continue
		}
		id := int(parsed)
		runtime.mu.Lock()
		waiter := runtime.pending[id]
		delete(runtime.pending, id)
		runtime.mu.Unlock()
		if waiter.response == nil {
			continue
		}
		if rpcError, ok := frame["error"]; ok {
			waiter.err <- newNativeRPCError(rpcError)
			continue
		}
		if raw, exists := frame["result"]; exists {
			result, ok := raw.(map[string]any)
			if !ok {
				result = map[string]any{"value": raw}
			}
			waiter.response <- result
			continue
		}
		waiter.err <- fmt.Errorf("codex rejected request")
	}
}

func (runtime *Runtime) handleNotification(method string, frame map[string]any) {
	runtime.mu.Lock()
	sessionID := runtime.sessionID
	if params, ok := frame["params"].(map[string]any); ok {
		if candidate, ok := params["threadId"].(string); ok && candidate != "" {
			if runtime.sessionID != "" && candidate != runtime.sessionID {
				runtime.mu.Unlock()
				return
			}
			sessionID = candidate
		}
	}
	switch method {
	case "turn/started", "turn/completed", "item/started", "item/completed":
		runtime.freshEmpty = false
		runtime.emptyRevision++
	}
	approvalID := ""
	if _, needsApproval := approvalMethods[method]; needsApproval {
		if nativeID, ok := frame["id"]; ok {
			approvalID = "codex:" + nativeRequestID(nativeID)
			runtime.pendingApprovals[approvalID] = nativeID
			runtime.approvalKinds[approvalID] = method
			if method == "item/tool/requestUserInput" {
				params, _ := frame["params"].(map[string]any)
				questions, _ := params["questions"].([]any)
				ids := map[string]bool{}
				for _, raw := range questions {
					q, _ := raw.(map[string]any)
					if id, _ := q["id"].(string); id != "" {
						ids[id] = true
					}
				}
				runtime.inputQuestions[approvalID] = ids
			}
			runtime.status = "waiting_approval"
		}
	}
	params, _ := frame["params"].(map[string]any)
	turn, _ := params["turn"].(map[string]any)
	turnID, _ := turn["id"].(string)
	if turnID == "" {
		turnID, _ = params["turnId"].(string)
	}
	item, _ := params["item"].(map[string]any)
	itemID, _ := params["itemId"].(string)
	if itemID == "" {
		itemID, _ = params["id"].(string)
	}
	if itemID == "" && item != nil {
		itemID, _ = item["id"].(string)
	}
	effectiveTurnID := turnID
	if effectiveTurnID == "" && itemID != "" {
		if tracked, ok := runtime.itemTools[itemID]; ok && tracked.turnID != "" {
			effectiveTurnID = tracked.turnID
		}
	}
	if effectiveTurnID == "" && runtime.activeTurnID != "" {
		effectiveTurnID = runtime.activeTurnID
	}
	commandID := ""
	if itemID != "" {
		if tracked, ok := runtime.itemTools[itemID]; ok && tracked.commandID != "" {
			commandID = tracked.commandID
		}
	}
	if commandID == "" && effectiveTurnID != "" {
		commandID = runtime.turnCommands[effectiveTurnID]
	}
	if commandID == "" && effectiveTurnID != "" && runtime.pendingCommandID != "" {
		commandID = runtime.pendingCommandID
		runtime.turnCommands[effectiveTurnID] = commandID
	}
	if commandID == "" && runtime.pendingCommandID != "" {
		commandID = runtime.pendingCommandID
	}
	if item != nil && item["type"] == "userMessage" {
		if clientID, _ := item["clientId"].(string); clientID != "" {
			commandID = clientID
		}
	}
	var (
		requestID   any
		decision    string
		toolSummary map[string]any
		notifTurnID string
	)
	switch method {
	case "turn/started":
		runtime.turnRevision++
		runtime.activeTurnID, runtime.status = turnID, "running"
		if len(runtime.pendingApprovals) > 0 || len(runtime.pendingHooks) > 0 {
			runtime.status = "waiting_approval"
		}
		runtime.signalTurnChangedLocked()
	case "hook/started", "hook/completed":
		run, _ := params["run"].(map[string]any)
		id, _ := run["id"].(string)
		if run["eventName"] == "permissionRequest" && id != "" {
			if runtime.pendingHooks == nil {
				runtime.pendingHooks = map[string]bool{}
			}
			if method == "hook/started" {
				runtime.pendingHooks[id] = true
			} else {
				delete(runtime.pendingHooks, id)
			}
			if len(runtime.pendingHooks) > 0 || len(runtime.pendingApprovals) > 0 {
				runtime.status = "waiting_approval"
			} else if runtime.activeTurnID != "" {
				runtime.status = "running"
			}
		}
	case "item/started":
		if itemID != "" && item != nil {
			if summary := codexRuntimeToolSummary(method, item); summary != nil {
				if runtime.itemTools == nil {
					runtime.itemTools = map[string]trackedToolItem{}
				}
				if len(runtime.itemTools) >= 256 {
					runtime.itemTools = map[string]trackedToolItem{}
				}
				runtime.itemTools[itemID] = trackedToolItem{
					turnID:    effectiveTurnID,
					commandID: commandID,
					tool:      cloneMap(summary),
				}
				toolSummary = summary
				notifTurnID = effectiveTurnID
			}
		}
	case "item/completed":
		if itemID != "" && item != nil {
			if summary := codexRuntimeToolSummary(method, item); summary != nil {
				toolSummary = summary
				notifTurnID = effectiveTurnID
			}
			delete(runtime.itemTools, itemID)
		}
	case "item/commandExecution/outputDelta", "item/fileChange/outputDelta", "item/mcpToolCall/progress":
		if itemID != "" {
			if tracked, ok := runtime.itemTools[itemID]; ok && tracked.tool != nil {
				toolSummary = cloneMap(tracked.tool)
			}
		}
		if toolSummary == nil {
			toolSummary = codexFallbackDeltaTool(method)
		}
		notifTurnID = effectiveTurnID
	case "turn/completed":
		runtime.turnRevision++
		prevTurn := runtime.activeTurnID
		runtime.pendingHooks = nil
		runtime.activeTurnID, runtime.status = "", "idle"
		runtime.activeTurnOptions = nil
		if turn["status"] == "failed" {
			runtime.status = "error"
		}
		if turnID == "" || turnID == prevTurn {
			runtime.pendingApprovals = map[string]any{}
			runtime.approvalKinds = map[string]string{}
			runtime.inputQuestions = map[string]map[string]bool{}
		}
		if len(runtime.completedTurns) >= 32 {
			runtime.completedTurns = map[string]string{}
		}
		runtime.completedTurns[turnID] = runtime.status
		delete(runtime.turnCommands, turnID)
		for id, tracked := range runtime.itemTools {
			if turnID == "" || tracked.turnID == "" || tracked.turnID == turnID {
				delete(runtime.itemTools, id)
			}
		}
		runtime.signalTurnChangedLocked()
	case "serverRequest/resolved":
		var reqID any
		if id, ok := params["requestId"]; ok && id != nil {
			reqID = id
		} else if id, ok := params["request_id"]; ok && id != nil {
			reqID = id
		}
		var recorded approvalResolution
		var hasRecorded bool
		if reqID != nil {
			approvalID = "codex:" + nativeRequestID(reqID)
			delete(runtime.pendingApprovals, approvalID)
			delete(runtime.approvalKinds, approvalID)
			delete(runtime.inputQuestions, approvalID)
			recorded, hasRecorded = runtime.resolvedApprovals[approvalID]
			delete(runtime.resolvedApprovals, approvalID)
		}
		requestID = reqID
		// Only attribute command_id to the approval command itself, never the active turn command.
		commandID = ""
		if hasRecorded && recorded.commandID != "" {
			commandID = recorded.commandID
		}
		rawDecision, _ := params["decision"].(string)
		if rawDecision == "" && hasRecorded {
			rawDecision = recorded.decision
		}
		decision = normalizeApprovalDecision(rawDecision)
		if decision != "" && params != nil {
			if existing, _ := params["decision"].(string); existing == "" {
				clonedFrame := cloneMap(frame)
				clonedParams := cloneMap(params)
				clonedParams["decision"] = decision
				clonedFrame["params"] = clonedParams
				frame = clonedFrame
			}
		}
		if len(runtime.pendingApprovals) == 0 && len(runtime.pendingHooks) == 0 {
			runtime.status = "idle"
			if runtime.activeTurnID != "" {
				runtime.status = "running"
			}
		}
	}
	status := runtime.status
	hasCallback := runtime.config.OnNotification != nil || runtime.config.OnNotifications != nil
	runtime.mu.Unlock()
	if id, isRequest := frame["id"]; isRequest && approvalID == "" {
		_ = runtime.send(map[string]any{"id": id, "error": map[string]any{"code": -32601, "message": "server request is not implemented by this runtime"}})
	}
	if hasCallback {
		notification := Notification{
			CommandID:  commandID,
			SessionID:  sessionID,
			Method:     method,
			ApprovalID: approvalID,
			RequestID:  requestID,
			Decision:   decision,
			TurnID:     notifTurnID,
			Tool:       toolSummary,
			Status:     status,
			Frame:      frame,
		}
		// Apply backpressure to native stdout instead of terminating a healthy
		// turn when a burst temporarily outruns durable event delivery.
		select {
		case runtime.notifications <- notification:
		case <-runtime.done:
		}
	}
}

func nativeRequestID(value any) string {
	if text, ok := value.(string); ok {
		encoded, _ := json.Marshal(text)
		return string(encoded)
	}
	if number, ok := value.(float64); ok && number == float64(int64(number)) {
		return fmt.Sprintf("%d", int64(number))
	}
	return fmt.Sprint(value)
}

func threadID(response map[string]any) string {
	thread, _ := response["thread"].(map[string]any)
	if thread == nil {
		if nested, ok := response["result"].(map[string]any); ok {
			thread, _ = nested["thread"].(map[string]any)
		}
	}
	sessionID, _ := thread["id"].(string)
	return sessionID
}

func (runtime *Runtime) failPending(err error) {
	runtime.mu.Lock()
	pending := runtime.pending
	runtime.pending = map[int]pendingRequest{}
	runtime.mu.Unlock()
	for _, waiter := range pending {
		waiter.err <- err
	}
}

func (runtime *Runtime) notify(method string, params map[string]any) error {
	return runtime.send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

func (runtime *Runtime) send(frame map[string]any) error {
	runtime.writeMu.Lock()
	defer runtime.writeMu.Unlock()
	runtime.mu.Lock()
	if runtime.closed || runtime.transportFailed || runtime.stdin == nil {
		runtime.mu.Unlock()
		return fmt.Errorf("codex runtime is closed")
	}
	stdin := runtime.stdin
	runtime.mu.Unlock()
	return json.NewEncoder(stdin).Encode(frame)
}

func (runtime *Runtime) Close() {
	runtime.mu.Lock()
	if runtime.closed {
		runtime.mu.Unlock()
		return
	}
	runtime.closed = true
	runtime.status = "error"
	runtime.signalTurnChangedLocked()
	close(runtime.done)
	command, sshSess, stdin, processDone := runtime.command, runtime.sshSession, runtime.stdin, runtime.processDone
	runtime.command, runtime.sshSession, runtime.stdin = nil, nil, nil
	runtime.mu.Unlock()
	runtime.failPending(fmt.Errorf("codex runtime is closed"))
	if stdin != nil {
		_ = stdin.Close()
	}
	if sshSess != nil {
		_ = sshSess.Close()
	}
	if command != nil && command.Process != nil && processDone != nil {
		select {
		case <-processDone:
		case <-time.After(time.Second):
			_ = command.Process.Kill()
			<-processDone
		}
	}
}

func normalizeApprovalDecision(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "accept", "accepted", "approve", "approved", "allow", "allowed", "accept_for_session", "acceptforsession":
		return "approved"
	case "decline", "declined", "reject", "rejected", "deny", "denied", "cancel", "canceled", "cancelled":
		return "rejected"
	default:
		return ""
	}
}

func conflictingSteerOptions(explicit, defaults, active map[string]any) []string {
	var conflicts []string
	seen := map[string]bool{}
	for key, val := range explicit {
		if key == "idle_only" {
			continue
		}
		if !optionMatches(active, key, val) {
			conflicts = append(conflicts, key)
			seen[key] = true
		}
	}
	if active != nil {
		for key, val := range defaults {
			if key == "idle_only" || seen[key] {
				continue
			}
			if _, overridden := explicit[key]; overridden {
				continue
			}
			if !optionMatches(active, key, val) {
				conflicts = append(conflicts, key)
				seen[key] = true
			}
		}
	}
	sort.Strings(conflicts)
	return conflicts
}

func optionMatches(active map[string]any, key string, want any) bool {
	if active == nil {
		return false
	}
	got, exists := active[key]
	if !exists {
		return false
	}
	return reflect.DeepEqual(got, want)
}

func codexRuntimeToolSummary(method string, item map[string]any) map[string]any {
	if item == nil {
		return nil
	}
	itemType, _ := item["type"].(string)
	rawStatus, _ := item["status"].(string)
	status := codexRuntimeToolStatus(method, rawStatus)
	switch itemType {
	case "commandExecution":
		cmd, _ := item["command"].(string)
		args := map[string]any{"command": cmd}
		if cwd, _ := item["cwd"].(string); cwd != "" {
			args["cwd"] = cwd
		}
		tool := map[string]any{"name": "commandExecution", "arguments": args, "status": status}
		if code, ok := item["exitCode"]; ok && code != nil {
			tool["exit_code"] = code
		}
		return tool
	case "fileChange":
		changes, _ := item["changes"].([]any)
		if changes == nil {
			changes = []any{}
		}
		return map[string]any{"name": "fileChange", "arguments": map[string]any{"changes": cloneSlice(changes)}, "status": status}
	case "mcpToolCall":
		toolName, _ := item["tool"].(string)
		name := "mcp:" + toolName
		if server, _ := item["server"].(string); server != "" {
			name = "mcp:" + server + "/" + toolName
		}
		args := cloneAny(item["arguments"])
		if args == nil {
			args = map[string]any{}
		}
		return map[string]any{"name": name, "arguments": args, "status": status}
	case "webSearch":
		args := map[string]any{}
		if query, _ := item["query"].(string); query != "" {
			args["query"] = query
		}
		return map[string]any{"name": "web_search", "arguments": args, "status": status}
	case "dynamicToolCall":
		name, _ := item["tool"].(string)
		if name == "" {
			name = "tool"
		}
		args := cloneAny(item["arguments"])
		if args == nil {
			args = map[string]any{}
		}
		return map[string]any{"name": name, "arguments": args, "status": status}
	case "collabAgentToolCall", "subAgentActivity":
		name, _ := item["tool"].(string)
		if name == "" {
			name = itemType
		}
		return map[string]any{"name": name, "arguments": cloneMap(item), "status": status}
	default:
		return nil
	}
}

func codexFallbackDeltaTool(method string) map[string]any {
	switch method {
	case "item/commandExecution/outputDelta":
		return map[string]any{"name": "commandExecution", "arguments": map[string]any{}, "status": "running"}
	case "item/fileChange/outputDelta":
		return map[string]any{"name": "fileChange", "arguments": map[string]any{"changes": []any{}}, "status": "running"}
	case "item/mcpToolCall/progress":
		return map[string]any{"name": "mcp", "arguments": map[string]any{}, "status": "running"}
	default:
		return nil
	}
}

func codexRuntimeToolStatus(method, raw string) string {
	if raw == "" {
		if method == "item/completed" {
			raw = "completed"
		} else {
			raw = "inProgress"
		}
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "inprogress", "in_progress", "running", "pending":
		return "running"
	case "failed", "declined", "error", "cancelled", "canceled":
		return "failed"
	case "completed", "succeeded":
		return "completed"
	default:
		return raw
	}
}

func cloneMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = cloneAny(v)
	}
	return out
}

func cloneSlice(in []any) []any {
	if in == nil {
		return nil
	}
	out := make([]any, len(in))
	for i, v := range in {
		out[i] = cloneAny(v)
	}
	return out
}

func cloneAny(v any) any {
	switch typed := v.(type) {
	case map[string]any:
		return cloneMap(typed)
	case []any:
		return cloneSlice(typed)
	default:
		return v
	}
}
