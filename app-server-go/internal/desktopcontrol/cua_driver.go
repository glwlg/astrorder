package desktopcontrol

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// CuaDriverBackendName identifies trycua/cua (cua-driver) as the active cross-platform driver.
	CuaDriverBackendName = BackendCuaDriver

	// cuaSessionLabel is repeated on session-scoped cua-driver calls so snapshot caches,
	// coordinate-downsize mapping, and synthetic cursor overlays stay coherent.
	cuaSessionLabel = "astrorder"

	// ExcludedCuaDriverTools documents tools never invoked by Astrorder's strict GUI allowlist.
	ExcludedCuaDriverTools = "browser_*,kill_app,run_script,set_config,install_extension,start_recording,stop_recording"
)

type cuaBounds struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type cuaWindowRecord struct {
	WindowID   int       `json:"window_id"`
	PID        int       `json:"pid"`
	AppName    string    `json:"app_name"`
	Title      string    `json:"title"`
	Bounds     cuaBounds `json:"bounds"`
	ZIndex     *int      `json:"z_index"`
	IsOnScreen bool      `json:"is_on_screen"`
	Minimized  bool      `json:"minimized"`
}

type cuaSnapshotState struct {
	SnapshotID string
	PID        int
	WindowID   int
	AppName    string
	Title      string
	Bounds     cuaBounds
}

// CuaDriver manages a lazy, idle-reaped trycua/cua (`cua-driver mcp`) stdio subprocess.
// It supports Windows, macOS, and Linux hosts with background-first window delivery
// (no cursor hijack or focus stealing) and explicit foreground escalation.
type CuaDriver struct {
	readConfig func(context.Context) Config
	// commandBuilder is overridable in unit tests to run a mock MCP stdio server.
	commandBuilder       func(cfg Config) (CommandSpec, error)
	supportsBringToFront bool

	mu         sync.Mutex
	client     *MCPStdioClient
	runningKey string
	runningCmd string
	idleTimer  *time.Timer

	stateMu       sync.RWMutex
	lastSnap      cuaSnapshotState
	heldFrontPID  int
	heldFrontHWND int
}

// NewCuaDriver constructs a cross-platform CuaDriver backed by the native cua-driver binary.
func NewCuaDriver(readConfig func(context.Context) Config) *CuaDriver {
	if readConfig == nil {
		readConfig = func(context.Context) Config { return DefaultConfig() }
	}
	return &CuaDriver{
		readConfig:           readConfig,
		commandBuilder:       buildCuaCommand,
		supportsBringToFront: runtime.GOOS == "windows",
	}
}

func (d *CuaDriver) Platform() string    { return runtime.GOOS }
func (d *CuaDriver) BackendName() string { return CuaDriverBackendName }

// Available reports whether a cua-driver executable can currently be resolved for cfg.
func (d *CuaDriver) Available(cfg Config) bool {
	_, err := d.commandBuilder(cfg)
	return err == nil
}

func (d *CuaDriver) Info(ctx context.Context) DriverInfo {
	cfg := d.readConfig(ctx)
	d.mu.Lock()
	running := d.client != nil && d.client.Alive()
	version := ""
	cmdSummary := d.runningCmd
	if running {
		version = d.client.ServerInfo().Version
	}
	d.mu.Unlock()

	supported := true
	detail := "已就绪（按需拉起 Cua Driver，默认后台静默操控不抢鼠标/焦点）"
	if cmdSummary == "" {
		if spec, err := d.commandBuilder(cfg); err == nil {
			cmdSummary = spec.Command + " " + strings.Join(spec.Args, " ")
		} else {
			supported = false
			cmdSummary = cfg.CuaCommand
			detail = err.Error()
		}
	}
	if running {
		detail = "Cua Driver 运行中（后台静默模式）"
		if version != "" {
			detail += " (" + formatVersion(version) + ")"
		}
	}
	return DriverInfo{
		Platform:  d.Platform(),
		Backend:   d.BackendName(),
		Supported: supported,
		Running:   running,
		Version:   version,
		Command:   cmdSummary,
		Detail:    detail,
	}
}

func (d *CuaDriver) Invoke(ctx context.Context, action string, payload map[string]any) (*CallResult, error) {
	if payload == nil {
		payload = map[string]any{}
	}
	act := strings.ToLower(strings.TrimSpace(action))

	// Pure sleep wait requires no subprocess round-trip.
	if act == "wait" && payloadString(payload, "condition") == "" {
		return d.invokeSleepWait(ctx, payload)
	}

	cfg := d.readConfig(ctx)
	client, err := d.ensureClient(ctx, cfg)
	if err != nil {
		return nil, err
	}

	res, err := d.dispatch(ctx, client, cfg, act, payload)
	if err != nil {
		if !client.Alive() {
			d.dropClient(client)
		}
		return nil, err
	}
	d.touchIdleTimer(cfg.IdleTimeoutSec)
	return res, nil
}

func (d *CuaDriver) TestConnection(ctx context.Context, override *Config) (DriverInfo, string, error) {
	cfg := d.readConfig(ctx)
	if override != nil {
		cfg = *override
	}
	spec, err := d.commandBuilder(cfg)
	if err != nil {
		return DriverInfo{
			Platform:  d.Platform(),
			Backend:   d.BackendName(),
			Supported: false,
			Running:   false,
			Command:   cfg.CuaCommand,
			Detail:    err.Error(),
		}, "", err
	}

	key := specKey(spec)
	d.mu.Lock()
	reuseLive := override == nil || (d.client != nil && d.client.Alive() && d.runningKey == key)
	d.mu.Unlock()

	var client *MCPStdioClient
	var ephemeral bool
	if reuseLive {
		client, err = d.ensureClient(ctx, cfg)
		if err != nil {
			return DriverInfo{
				Platform:  d.Platform(),
				Backend:   d.BackendName(),
				Supported: true,
				Running:   false,
				Command:   spec.Command + " " + strings.Join(spec.Args, " "),
				Detail:    err.Error(),
			}, "", err
		}
	} else {
		client, err = StartMCPStdio(ctx, spec.Command, spec.Args, spec.Env)
		if err != nil {
			return DriverInfo{
				Platform:  d.Platform(),
				Backend:   d.BackendName(),
				Supported: true,
				Running:   false,
				Command:   spec.Command + " " + strings.Join(spec.Args, " "),
				Detail:    err.Error(),
			}, "", err
		}
		ephemeral = true
		defer func() { _ = client.Close() }()
	}

	screenRes, err := client.CallTool(ctx, "get_screen_size", map[string]any{"session": cuaSessionLabel})
	if err != nil {
		if !ephemeral && !client.Alive() {
			d.dropClient(client)
		}
		return DriverInfo{
			Platform:  d.Platform(),
			Backend:   d.BackendName(),
			Supported: true,
			Running:   client.Alive(),
			Version:   client.ServerInfo().Version,
			Command:   spec.Command + " " + strings.Join(spec.Args, " "),
			Detail:    err.Error(),
		}, "", err
	}

	winCount := -1
	if winRes, wErr := client.CallTool(ctx, "list_windows", map[string]any{
		"session":        cuaSessionLabel,
		"on_screen_only": true,
	}); wErr == nil && winRes != nil && !winRes.IsError {
		wins := parseCuaWindows(winRes.StructuredContent)
		winCount = len(wins)
	}

	if !ephemeral {
		d.touchIdleTimer(cfg.IdleTimeoutSec)
	}

	version := client.ServerInfo().Version
	firstLine := firstNonEmptyLine(screenRes.Text)
	msg := fmt.Sprintf("连接成功：Cua Driver %s", formatVersion(version))
	if firstLine != "" {
		msg += " · " + strings.TrimPrefix(firstLine, "✅ ")
	}
	if winCount >= 0 {
		msg += fmt.Sprintf(" · %d 个可见窗口", winCount)
	}
	return DriverInfo{
		Platform:  d.Platform(),
		Backend:   d.BackendName(),
		Supported: true,
		Running:   !ephemeral && client.Alive(),
		Version:   version,
		Command:   spec.Command + " " + strings.Join(spec.Args, " "),
		Detail:    msg,
	}, msg, nil
}

func (d *CuaDriver) Close(_ context.Context) error {
	d.mu.Lock()
	client := d.client
	d.client = nil
	d.runningKey = ""
	d.runningCmd = ""
	if d.idleTimer != nil {
		d.idleTimer.Stop()
		d.idleTimer = nil
	}
	d.mu.Unlock()

	d.stateMu.Lock()
	d.lastSnap = cuaSnapshotState{}
	d.heldFrontPID = 0
	d.heldFrontHWND = 0
	d.stateMu.Unlock()

	if client != nil {
		return client.Close()
	}
	return nil
}

func (d *CuaDriver) ensureClient(ctx context.Context, cfg Config) (*MCPStdioClient, error) {
	spec, err := d.commandBuilder(cfg)
	if err != nil {
		return nil, err
	}
	key := specKey(spec)

	d.mu.Lock()
	if d.client != nil && d.client.Alive() && d.runningKey == key {
		c := d.client
		d.mu.Unlock()
		return c, nil
	}
	old := d.client
	d.client = nil
	d.runningKey = ""
	d.runningCmd = ""
	if d.idleTimer != nil {
		d.idleTimer.Stop()
		d.idleTimer = nil
	}
	d.mu.Unlock()

	if old != nil {
		_ = old.Close()
	}

	client, err := StartMCPStdio(ctx, spec.Command, spec.Args, spec.Env)
	if err != nil {
		return nil, err
	}

	d.mu.Lock()
	if d.client != nil && d.client.Alive() && d.runningKey == key {
		existing := d.client
		d.mu.Unlock()
		_ = client.Close()
		return existing, nil
	}
	d.client = client
	d.runningKey = key
	d.runningCmd = spec.Command + " " + strings.Join(spec.Args, " ")
	d.mu.Unlock()

	d.touchIdleTimer(cfg.IdleTimeoutSec)
	return client, nil
}

func (d *CuaDriver) dropClient(target *MCPStdioClient) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.client == target {
		d.client = nil
		d.runningKey = ""
		d.runningCmd = ""
		if d.idleTimer != nil {
			d.idleTimer.Stop()
			d.idleTimer = nil
		}
	}
}

func (d *CuaDriver) touchIdleTimer(timeoutSec int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.idleTimer != nil {
		d.idleTimer.Stop()
		d.idleTimer = nil
	}
	if timeoutSec <= 0 || d.client == nil {
		return
	}
	target := d.client
	d.idleTimer = time.AfterFunc(time.Duration(timeoutSec)*time.Second, func() {
		d.mu.Lock()
		if d.client != target {
			d.mu.Unlock()
			return
		}
		d.client = nil
		d.runningKey = ""
		d.runningCmd = ""
		d.idleTimer = nil
		d.mu.Unlock()
		_ = target.Close()
	})
}

func (d *CuaDriver) getLastSnap() cuaSnapshotState {
	d.stateMu.RLock()
	defer d.stateMu.RUnlock()
	return d.lastSnap
}

func (d *CuaDriver) setLastSnap(s cuaSnapshotState) {
	d.stateMu.Lock()
	d.lastSnap = s
	d.stateMu.Unlock()
}

func (d *CuaDriver) dispatch(ctx context.Context, client *MCPStdioClient, cfg Config, action string, payload map[string]any) (*CallResult, error) {
	switch action {
	case "displays":
		return d.invokeDisplays(ctx, client)
	case "windows":
		return d.invokeWindows(ctx, client, payload)
	case "snapshot":
		return d.invokeSnapshot(ctx, client, payload)
	case "screenshot":
		return d.invokeScreenshot(ctx, client, payload)
	case "app":
		return d.invokeApp(ctx, client, cfg, payload)
	case "click":
		return d.invokeClick(ctx, client, cfg, payload)
	case "type":
		return d.invokeType(ctx, client, cfg, payload)
	case "scroll":
		return d.invokeScroll(ctx, client, cfg, payload)
	case "move":
		return d.invokeMove(ctx, client, cfg, payload)
	case "shortcut":
		return d.invokeShortcut(ctx, client, cfg, payload)
	case "wait":
		return d.invokeConditionWait(ctx, client, payload)
	case "clipboard":
		return d.invokeClipboard(ctx, client, payload)
	case "multi_select":
		return d.invokeMultiSelect(ctx, client, cfg, payload)
	case "multi_edit":
		return d.invokeMultiEdit(ctx, client, cfg, payload)
	case "steps":
		return d.invokeSteps(ctx, client, cfg, payload)
	default:
		return nil, fmt.Errorf("%w: %q", ErrUnknownAction, action)
	}
}

// ensureSteadyForeground activates (pid, windowID) once via bring_to_front so subsequent
// foreground SendInput calls execute smoothly without per-action flash-in/flash-out flicker.
func (d *CuaDriver) ensureSteadyForeground(ctx context.Context, client *MCPStdioClient, pid, windowID int, force bool) {
	if !d.supportsBringToFront || pid <= 0 {
		return
	}
	if !force {
		d.stateMu.RLock()
		alreadyHeld := d.heldFrontPID == pid && (windowID == 0 || d.heldFrontHWND == windowID)
		d.stateMu.RUnlock()
		if alreadyHeld {
			return
		}
	}
	args := map[string]any{
		"session": cuaSessionLabel,
		"pid":     pid,
	}
	if windowID > 0 {
		args["window_id"] = windowID
	}
	if res, err := client.CallTool(ctx, "bring_to_front", args); err == nil && res != nil && !res.IsError {
		d.stateMu.Lock()
		d.heldFrontPID = pid
		d.heldFrontHWND = windowID
		d.stateMu.Unlock()
	}
}

func (d *CuaDriver) wrapResult(action string, res *mcpToolResult) *CallResult {
	out := &CallResult{
		Platform: d.Platform(),
		Backend:  d.BackendName(),
		Action:   action,
		Text:     res.Text,
		Images:   res.Images,
		IsError:  res.IsError,
	}
	if len(res.StructuredContent) > 0 {
		var data map[string]any
		if err := json.Unmarshal(res.StructuredContent, &data); err == nil && len(data) > 0 {
			out.Data = data
		}
	}
	return out
}

func (d *CuaDriver) invokeDisplays(ctx context.Context, client *MCPStdioClient) (*CallResult, error) {
	res, err := client.CallTool(ctx, "get_screen_size", map[string]any{"session": cuaSessionLabel})
	if err != nil {
		return nil, err
	}
	out := d.wrapResult("displays", res)
	var sc struct {
		Width       int     `json:"width"`
		Height      int     `json:"height"`
		ScaleFactor float64 `json:"scale_factor"`
	}
	if len(res.StructuredContent) > 0 && json.Unmarshal(res.StructuredContent, &sc) == nil && sc.Width > 0 && sc.Height > 0 {
		if sc.ScaleFactor <= 0 {
			sc.ScaleFactor = 1.0
		}
		out.Text = fmt.Sprintf("Display 0: %dx%d (primary, scale %.2f)\n%s", sc.Width, sc.Height, sc.ScaleFactor, strings.TrimSpace(res.Text))
	}
	return out, nil
}

func (d *CuaDriver) invokeWindows(ctx context.Context, client *MCPStdioClient, payload map[string]any) (*CallResult, error) {
	args := map[string]any{"session": cuaSessionLabel}
	if app := payloadString(payload, "app", "name"); app != "" {
		args["app"] = app
	}
	if rawPID, ok := payload["pid"]; ok && rawPID != nil {
		if pid, ok := coerceInt(rawPID); ok && pid > 0 {
			args["pid"] = pid
		}
	}
	if rawOnScreen, ok := payload["on_screen_only"]; ok && rawOnScreen != nil {
		if b, ok := coerceBool(rawOnScreen); ok {
			args["on_screen_only"] = b
		}
	} else if rawOnScreen, ok := payload["on_screen"]; ok && rawOnScreen != nil {
		if b, ok := coerceBool(rawOnScreen); ok {
			args["on_screen_only"] = b
		}
	}
	res, err := client.CallTool(ctx, "list_windows", args)
	if err != nil {
		return nil, err
	}
	return d.wrapResult("windows", res), nil
}

func (d *CuaDriver) invokeSnapshot(ctx context.Context, client *MCPStdioClient, payload map[string]any) (*CallResult, error) {
	// If caller explicitly asked for desktop-level screenshot without UI tree, route to get_desktop_state.
	useUITree := true
	if raw, ok := payload["use_ui_tree"]; ok && raw != nil {
		if b, ok := coerceBool(raw); ok {
			useUITree = b
		}
	}
	useVision := false
	if raw, ok := payload["use_vision"]; ok && raw != nil {
		if b, ok := coerceBool(raw); ok {
			useVision = b
		}
	}
	if !useUITree {
		useVision = true
	}

	if strings.EqualFold(payloadString(payload, "scope"), "desktop") && !hasExplicitWindowRef(payload) {
		return d.invokeScreenshot(ctx, client, payload)
	}

	target, visibleSummary, err := d.resolveWindowForObservation(ctx, client, payload)
	if err != nil {
		return nil, err
	}

	args := map[string]any{
		"session":                    cuaSessionLabel,
		"pid":                        target.PID,
		"window_id":                  target.WindowID,
		"include_screenshot":         useVision,
		"include_accessibility_tree": useUITree,
		"tree_format":                "markdown",
	}
	if q := payloadString(payload, "query"); q != "" {
		args["query"] = q
	}
	if since := payloadString(payload, "since"); since != "" {
		args["since"] = since
	}
	if rawMax, ok := payload["max_elements"]; ok && rawMax != nil {
		if n, ok := coerceInt(rawMax); ok && n > 0 {
			args["max_elements"] = n
		}
	}
	if rawDepth, ok := payload["max_depth"]; ok && rawDepth != nil {
		if n, ok := coerceInt(rawDepth); ok && n > 0 {
			args["max_depth"] = n
		}
	}
	if rawDim, ok := payload["max_image_dimension"]; ok && rawDim != nil {
		if n, ok := coerceInt(rawDim); ok && n >= 0 {
			args["max_image_dimension"] = n
		}
	}

	res, err := client.CallTool(ctx, "get_window_state", args)
	if err != nil {
		return nil, err
	}
	d.updateSnapFromStructured(res.StructuredContent, target)
	out := d.wrapResult("snapshot", res)
	if visibleSummary != "" && !res.IsError {
		out.Text = strings.TrimSpace(out.Text) + "\n\n" + visibleSummary
	}
	return out, nil
}

func (d *CuaDriver) invokeScreenshot(ctx context.Context, client *MCPStdioClient, payload map[string]any) (*CallResult, error) {
	// If a specific window is targeted, capture that window directly in the background without raising it!
	if hasExplicitWindowRef(payload) {
		target, _, err := d.resolveWindowForObservation(ctx, client, payload)
		if err != nil {
			return nil, err
		}
		args := map[string]any{
			"session":                    cuaSessionLabel,
			"pid":                        target.PID,
			"window_id":                  target.WindowID,
			"include_accessibility_tree": false,
			"include_screenshot":         true,
		}
		if rawDim, ok := payload["max_image_dimension"]; ok && rawDim != nil {
			if n, ok := coerceInt(rawDim); ok && n >= 0 {
				args["max_image_dimension"] = n
			}
		} else {
			// Native 1:1 window screenshot pixels so coordinates map directly to drag/click!
			args["max_image_dimension"] = 0
		}
		res, err := client.CallTool(ctx, "get_window_state", args)
		if err != nil {
			return nil, err
		}
		d.updateSnapFromStructured(res.StructuredContent, target)
		out := d.wrapResult("screenshot", res)
		if rawRegion, ok := payload["region"]; ok && rawRegion != nil {
			if err := cropCallResultImages(out, rawRegion); err != nil {
				return nil, err
			}
		}
		return out, nil
	}

	args := map[string]any{"session": cuaSessionLabel}
	if rawDim, ok := payload["max_image_dimension"]; ok && rawDim != nil {
		if n, ok := coerceInt(rawDim); ok && n >= 0 {
			args["max_image_dimension"] = n
		}
	}
	res, err := client.CallTool(ctx, "get_desktop_state", args)
	if err != nil {
		return nil, err
	}
	out := d.wrapResult("screenshot", res)
	if rawRegion, ok := payload["region"]; ok && rawRegion != nil {
		if err := cropCallResultImages(out, rawRegion); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (d *CuaDriver) invokeApp(ctx context.Context, client *MCPStdioClient, cfg Config, payload map[string]any) (*CallResult, error) {
	mode := strings.ToLower(payloadString(payload, "mode"))
	if mode == "" {
		mode = "launch"
	}

	switch mode {
	case "launch", "launch_executable":
		args := map[string]any{"session": cuaSessionLabel}
		if exe := payloadString(payload, "executable", "path"); exe != "" {
			args["path"] = exe
		}
		if aumid := payloadString(payload, "aumid"); aumid != "" {
			args["aumid"] = aumid
		}
		if name := payloadString(payload, "name", "app"); name != "" {
			if strings.Contains(name, "!") && args["aumid"] == nil {
				args["aumid"] = name
			} else {
				args["name"] = name
			}
		}
		if launchPath := payloadString(payload, "launch_path"); launchPath != "" {
			args["launch_path"] = launchPath
		}
		if rawMin, ok := payload["start_minimized"]; ok && rawMin != nil {
			if b, ok := coerceBool(rawMin); ok {
				args["start_minimized"] = b
			}
		}
		if rawArgs, ok := payload["args"]; ok && rawArgs != nil {
			if extra := parseArgsList(rawArgs); len(extra) > 0 {
				args["additional_arguments"] = extra
			}
		}
		if args["path"] == nil && args["name"] == nil && args["aumid"] == nil && args["launch_path"] == nil {
			return nil, fmt.Errorf("%w: app launch requires 'name', 'executable', or 'aumid'", ErrInvalidInput)
		}
		res, err := client.CallTool(ctx, "launch_app", args)
		if err != nil {
			return nil, err
		}
		d.updateSnapFromLaunch(res.StructuredContent)
		if (cfg.ForegroundPolicy == ForegroundPolicyAlways || normalizeDeliveryMode(payload) == "foreground") && !payloadBool(payload, "start_minimized") {
			snap := d.getLastSnap()
			d.ensureSteadyForeground(ctx, client, snap.PID, snap.WindowID, true)
		}
		return d.wrapResult("app", res), nil

	case "switch", "focus":
		target, _, err := d.resolveWindowForObservation(ctx, client, payload)
		if err != nil {
			return nil, err
		}
		prev := d.getLastSnap()
		snapID := ""
		if prev.PID == target.PID && prev.WindowID == target.WindowID {
			snapID = prev.SnapshotID
		}
		d.setLastSnap(cuaSnapshotState{
			SnapshotID: snapID,
			PID:        target.PID,
			WindowID:   target.WindowID,
			AppName:    target.AppName,
			Title:      target.Title,
			Bounds:     target.Bounds,
		})
		// Unless caller explicitly requested background-only binding, activate the window
		// cleanly once via bring_to_front so subsequent interactions do not flash back and forth.
		stayBackground := normalizeDeliveryMode(payload) == "background" || payloadBool(payload, "background")
		statusLabel := "已切换到前景窗口"
		if !stayBackground && cfg.ForegroundPolicy != ForegroundPolicyStrictBackground {
			d.ensureSteadyForeground(ctx, client, target.PID, target.WindowID, true)
		} else {
			statusLabel = "已锁定目标窗口（后台无干扰）"
		}
		return &CallResult{
			Platform: d.Platform(),
			Backend:  d.BackendName(),
			Action:   "app",
			Text: fmt.Sprintf("%s：%s (%s, pid=%d, window_id=%d, bounds=%.0f,%.0f %.0fx%.0f)",
				statusLabel, target.Title, target.AppName, target.PID, target.WindowID,
				target.Bounds.X, target.Bounds.Y, target.Bounds.Width, target.Bounds.Height),
			Data: map[string]any{
				"pid":       target.PID,
				"window_id": target.WindowID,
				"app_name":  target.AppName,
				"title":     target.Title,
				"bounds":    target.Bounds,
			},
		}, nil

	case "resize":
		target, _, err := d.resolveWindowForObservation(ctx, client, payload)
		if err != nil {
			return nil, err
		}
		x := target.Bounds.X
		y := target.Bounds.Y
		w := target.Bounds.Width
		h := target.Bounds.Height
		if rawLoc, ok := payload["window_loc"]; ok && rawLoc != nil {
			pair, err := coerceIntPair(rawLoc)
			if err != nil {
				return nil, err
			}
			x, y = float64(pair[0]), float64(pair[1])
		}
		if rawSize, ok := payload["window_size"]; ok && rawSize != nil {
			pair, err := coerceIntPair(rawSize)
			if err != nil {
				return nil, err
			}
			w, h = float64(pair[0]), float64(pair[1])
		}
		if w < 1 || h < 1 {
			return nil, fmt.Errorf("%w: resize requires positive window_size [width,height]", ErrInvalidInput)
		}
		res, err := client.CallTool(ctx, "set_window_frame", map[string]any{
			"session":   cuaSessionLabel,
			"pid":       target.PID,
			"window_id": target.WindowID,
			"x":         x,
			"y":         y,
			"width":     w,
			"height":    h,
		})
		if err != nil {
			return nil, err
		}
		return d.wrapResult("app", res), nil

	default:
		return nil, fmt.Errorf("%w: unsupported app mode %q", ErrInvalidInput, mode)
	}
}

func (d *CuaDriver) invokeClick(ctx context.Context, client *MCPStdioClient, cfg Config, payload map[string]any) (*CallResult, error) {
	clicks := 1
	if raw, ok := payload["clicks"]; ok && raw != nil {
		if n, ok := coerceInt(raw); ok && n >= 0 {
			clicks = n
		}
	}
	if clicks == 0 {
		return d.invokeMove(ctx, client, cfg, payload)
	}
	if clicks > 3 {
		clicks = 3
	}

	args := map[string]any{"session": cuaSessionLabel}
	if btn := strings.ToLower(payloadString(payload, "button")); btn != "" {
		args["button"] = btn
	}
	if clicks > 1 {
		args["count"] = clicks
	}
	if act := payloadString(payload, "action"); act != "" {
		args["action"] = act
	}

	var targetPID, targetWID int
	if token, ok, err := d.resolveElementToken(payload); err != nil {
		return nil, err
	} else if ok {
		args["element_token"] = token
		applyDeliveryMode(args, cfg, payload, false)
		snap := d.getLastSnap()
		targetPID, targetWID = snap.PID, snap.WindowID
	} else if rawLoc, hasLoc := payload["loc"]; hasLoc && rawLoc != nil {
		pair, err := coerceIntPair(rawLoc)
		if err != nil {
			return nil, err
		}
		args["x"] = pair[0]
		args["y"] = pair[1]
		if err := d.applyPointerScope(ctx, client, cfg, args, payload); err != nil {
			return nil, err
		}
		targetPID, _ = coerceInt(args["pid"])
		targetWID, _ = coerceInt(args["window_id"])
	} else {
		return nil, fmt.Errorf("%w: click requires 'element_token', 'label', or 'loc' ([x,y])", ErrInvalidInput)
	}

	if d.shouldHoldForeground(cfg, args["delivery_mode"]) {
		d.ensureSteadyForeground(ctx, client, targetPID, targetWID, false)
	}
	res, err := client.CallTool(ctx, "click", args)
	if err != nil {
		return nil, err
	}
	return d.wrapResult("click", res), nil
}

func (d *CuaDriver) invokeType(ctx context.Context, client *MCPStdioClient, cfg Config, payload map[string]any) (*CallResult, error) {
	text, hasText := payloadRawString(payload, "text")
	if !hasText {
		return nil, fmt.Errorf("%w: type requires 'text'", ErrInvalidInput)
	}
	clearFirst := payloadBool(payload, "clear")
	pressEnter := payloadBool(payload, "press_enter")

	token, hasToken, err := d.resolveElementToken(payload)
	if err != nil {
		return nil, err
	}

	// Atomic UIA ValuePattern replacement when targeting an element with clear=true.
	if hasToken && clearFirst {
		svArgs := map[string]any{
			"session":       cuaSessionLabel,
			"element_token": token,
			"value":         text,
		}
		applyDeliveryMode(svArgs, cfg, payload, false)
		if d.shouldHoldForeground(cfg, svArgs["delivery_mode"]) {
			snap := d.getLastSnap()
			d.ensureSteadyForeground(ctx, client, snap.PID, snap.WindowID, false)
		}
		res, err := client.CallTool(ctx, "set_value", svArgs)
		if err != nil {
			return nil, err
		}
		if pressEnter && !res.IsError {
			pkArgs := map[string]any{
				"session":       cuaSessionLabel,
				"element_token": token,
				"key":           "return",
			}
			applyDeliveryMode(pkArgs, cfg, payload, false)
			if enterRes, eErr := client.CallTool(ctx, "press_key", pkArgs); eErr == nil && enterRes != nil {
				res.Text = strings.TrimSpace(res.Text + "\n" + enterRes.Text)
			}
		}
		return d.wrapResult("type", res), nil
	}

	args := map[string]any{
		"session": cuaSessionLabel,
		"text":    text,
	}
	if rawDelay, ok := payload["delay_ms"]; ok && rawDelay != nil {
		if n, ok := coerceInt(rawDelay); ok && n >= 0 {
			if n > 200 {
				n = 200
			}
			args["delay_ms"] = n
		}
	}

	var keyTarget map[string]any
	var targetPID, targetWID int
	if hasToken {
		args["element_token"] = token
		applyDeliveryMode(args, cfg, payload, false)
		keyTarget = map[string]any{"session": cuaSessionLabel, "element_token": token}
		applyDeliveryMode(keyTarget, cfg, payload, false)
		snap := d.getLastSnap()
		targetPID, targetWID = snap.PID, snap.WindowID
	} else if rawLoc, hasLoc := payload["loc"]; hasLoc && rawLoc != nil {
		pair, err := coerceIntPair(rawLoc)
		if err != nil {
			return nil, err
		}
		if hasExplicitWindowRef(payload) || strings.EqualFold(payloadString(payload, "scope"), "window") {
			target, _, err := d.resolveWindowForObservation(ctx, client, payload)
			if err != nil {
				return nil, err
			}
			targetPID, targetWID = target.PID, target.WindowID
			args["pid"] = target.PID
			args["window_id"] = target.WindowID
			args["x"] = pair[0]
			args["y"] = pair[1]
			args["scope"] = "window"
			applyDeliveryMode(args, cfg, payload, false)
			keyTarget = map[string]any{"session": cuaSessionLabel, "pid": target.PID, "window_id": target.WindowID, "scope": "window"}
			applyDeliveryMode(keyTarget, cfg, payload, false)
		} else {
			// Desktop scope: click to focus first, then type into foreground app.
			clickArgs := map[string]any{
				"session": cuaSessionLabel,
				"scope":   "desktop",
				"x":       pair[0],
				"y":       pair[1],
			}
			if _, err := client.CallTool(ctx, "click", clickArgs); err != nil {
				return nil, err
			}
			args["scope"] = "desktop"
			keyTarget = map[string]any{"session": cuaSessionLabel, "scope": "desktop"}
		}
	} else if hasExplicitWindowRef(payload) {
		target, _, err := d.resolveWindowForObservation(ctx, client, payload)
		if err != nil {
			return nil, err
		}
		targetPID, targetWID = target.PID, target.WindowID
		args["pid"] = target.PID
		args["window_id"] = target.WindowID
		args["scope"] = "window"
		applyDeliveryMode(args, cfg, payload, false)
		keyTarget = map[string]any{"session": cuaSessionLabel, "pid": target.PID, "window_id": target.WindowID, "scope": "window"}
		applyDeliveryMode(keyTarget, cfg, payload, false)
	} else {
		args["scope"] = "desktop"
		keyTarget = map[string]any{"session": cuaSessionLabel, "scope": "desktop"}
	}

	if d.shouldHoldForeground(cfg, args["delivery_mode"]) {
		d.ensureSteadyForeground(ctx, client, targetPID, targetWID, false)
	}

	if clearFirst {
		clr := cloneMap(keyTarget)
		clr["keys"] = []string{"ctrl", "a"}
		_, _ = client.CallTool(ctx, "hotkey", clr)
		del := cloneMap(keyTarget)
		del["key"] = "delete"
		_, _ = client.CallTool(ctx, "press_key", del)
	}

	res, err := client.CallTool(ctx, "type_text", args)
	if err != nil {
		return nil, err
	}
	if pressEnter && !res.IsError {
		pk := cloneMap(keyTarget)
		pk["key"] = "return"
		if enterRes, eErr := client.CallTool(ctx, "press_key", pk); eErr == nil && enterRes != nil {
			res.Text = strings.TrimSpace(res.Text + "\n" + enterRes.Text)
		}
	}
	return d.wrapResult("type", res), nil
}

func (d *CuaDriver) invokeScroll(ctx context.Context, client *MCPStdioClient, cfg Config, payload map[string]any) (*CallResult, error) {
	dir := strings.ToLower(payloadString(payload, "direction"))
	if dir == "" {
		if strings.EqualFold(payloadString(payload, "type", "scroll_type"), "horizontal") {
			dir = "right"
		} else {
			dir = "down"
		}
	}
	amount := 3
	if raw, ok := payload["wheel_times"]; ok && raw != nil {
		if n, ok := coerceInt(raw); ok && n > 0 {
			if n > 50 {
				n = 50
			}
			amount = n
		}
	}
	args := map[string]any{
		"session":   cuaSessionLabel,
		"direction": dir,
		"amount":    amount,
	}
	if by := strings.ToLower(payloadString(payload, "by")); by == "line" || by == "page" {
		args["by"] = by
	}

	if token, ok, err := d.resolveElementToken(payload); err != nil {
		return nil, err
	} else if ok {
		args["element_token"] = token
		applyDeliveryMode(args, cfg, payload, false)
	} else if rawLoc, hasLoc := payload["loc"]; hasLoc && rawLoc != nil {
		pair, err := coerceIntPair(rawLoc)
		if err != nil {
			return nil, err
		}
		args["x"] = pair[0]
		args["y"] = pair[1]
		if err := d.applyPointerScope(ctx, client, cfg, args, payload); err != nil {
			return nil, err
		}
	} else if hasExplicitWindowRef(payload) {
		target, _, err := d.resolveWindowForObservation(ctx, client, payload)
		if err != nil {
			return nil, err
		}
		args["pid"] = target.PID
		args["window_id"] = target.WindowID
		args["scope"] = "window"
		applyDeliveryMode(args, cfg, payload, false)
	} else if snap := d.getLastSnap(); snap.PID > 0 && snap.WindowID > 0 {
		args["pid"] = snap.PID
		args["window_id"] = snap.WindowID
		args["scope"] = "window"
		applyDeliveryMode(args, cfg, payload, false)
	} else {
		args["scope"] = "desktop"
	}

	if d.shouldHoldForeground(cfg, args["delivery_mode"]) {
		pid, _ := coerceInt(args["pid"])
		wid, _ := coerceInt(args["window_id"])
		d.ensureSteadyForeground(ctx, client, pid, wid, false)
	}
	res, err := client.CallTool(ctx, "scroll", args)
	if err != nil {
		return nil, err
	}
	return d.wrapResult("scroll", res), nil
}

func (d *CuaDriver) invokeMove(ctx context.Context, client *MCPStdioClient, cfg Config, payload map[string]any) (*CallResult, error) {
	isDrag := payloadBool(payload, "drag")
	rawLoc, hasLoc := payload["loc"]
	if !hasLoc || rawLoc == nil {
		return nil, fmt.Errorf("%w: move requires 'loc' ([x,y])", ErrInvalidInput)
	}
	toPair, err := coerceIntPair(rawLoc)
	if err != nil {
		return nil, err
	}

	if !isDrag {
		args := map[string]any{
			"session": cuaSessionLabel,
			"x":       toPair[0],
			"y":       toPair[1],
		}
		if hasExplicitWindowRef(payload) || strings.EqualFold(payloadString(payload, "scope"), "window") {
			target, _, err := d.resolveWindowForObservation(ctx, client, payload)
			if err != nil {
				return nil, err
			}
			args["scope"] = "window"
			args["target"] = map[string]any{"kind": "window", "pid": target.PID, "window_id": target.WindowID}
		} else {
			args["scope"] = "desktop"
		}
		res, err := client.CallTool(ctx, "move_cursor", args)
		if err != nil {
			return nil, err
		}
		return d.wrapResult("move", res), nil
	}

	// Drag gesture.
	var fromPair []int
	if rawFrom, ok := payload["from_loc"]; ok && rawFrom != nil {
		fromPair, err = coerceIntPair(rawFrom)
		if err != nil {
			return nil, err
		}
	} else {
		posRes, pErr := client.CallTool(ctx, "get_cursor_position", map[string]any{"session": cuaSessionLabel})
		if pErr != nil || posRes == nil {
			return nil, fmt.Errorf("%w: drag requires 'from_loc' ([x,y])", ErrInvalidInput)
		}
		var pos struct {
			X float64 `json:"x"`
			Y float64 `json:"y"`
		}
		if err := json.Unmarshal(posRes.StructuredContent, &pos); err != nil {
			return nil, fmt.Errorf("%w: drag requires 'from_loc' ([x,y])", ErrInvalidInput)
		}
		fromPair = []int{int(math.Round(pos.X)), int(math.Round(pos.Y))}
	}

	args := map[string]any{
		"session": cuaSessionLabel,
		"from_x":  fromPair[0],
		"from_y":  fromPair[1],
		"to_x":    toPair[0],
		"to_y":    toPair[1],
	}
	if btn := strings.ToLower(payloadString(payload, "button")); btn != "" {
		args["button"] = btn
	}
	if rawSteps, ok := payload["steps"]; ok && rawSteps != nil {
		if n, ok := coerceInt(rawSteps); ok && n >= 1 {
			if n > 200 {
				n = 200
			}
			args["steps"] = n
		}
	}
	if rawMs, ok := payload["duration_ms"]; ok && rawMs != nil {
		if n, ok := coerceInt(rawMs); ok && n >= 0 {
			if n > 10000 {
				n = 10000
			}
			args["duration_ms"] = n
		}
	} else if rawDur, ok := payload["duration"]; ok && rawDur != nil {
		if f, ok := coerceFloat(rawDur); ok && f >= 0 {
			ms := int(math.Round(f * 1000))
			if ms > 10000 {
				ms = 10000
			}
			args["duration_ms"] = ms
		}
	}

	if err := d.applyPointerScope(ctx, client, cfg, args, payload); err != nil {
		return nil, err
	}
	if d.shouldHoldForeground(cfg, args["delivery_mode"]) {
		pid, _ := coerceInt(args["pid"])
		wid, _ := coerceInt(args["window_id"])
		d.ensureSteadyForeground(ctx, client, pid, wid, false)
	}

	res, err := client.CallTool(ctx, "drag", args)
	if err != nil {
		return nil, err
	}
	return d.wrapResult("move", res), nil
}

func (d *CuaDriver) invokeShortcut(ctx context.Context, client *MCPStdioClient, cfg Config, payload map[string]any) (*CallResult, error) {
	raw := payloadString(payload, "shortcut", "keys")
	if raw == "" {
		return nil, fmt.Errorf("%w: shortcut requires 'shortcut' (e.g. 'ctrl+c')", ErrInvalidInput)
	}
	keys := parseCuaKeyCombo(raw)
	if len(keys) == 0 {
		return nil, fmt.Errorf("%w: invalid shortcut %q", ErrInvalidInput, raw)
	}

	args := map[string]any{"session": cuaSessionLabel}
	var targetPID, targetWID int
	if token, ok, err := d.resolveElementToken(payload); err != nil {
		return nil, err
	} else if ok {
		args["element_token"] = token
		applyDeliveryMode(args, cfg, payload, false)
		snap := d.getLastSnap()
		targetPID, targetWID = snap.PID, snap.WindowID
	} else if hasExplicitWindowRef(payload) {
		target, _, err := d.resolveWindowForObservation(ctx, client, payload)
		if err != nil {
			return nil, err
		}
		targetPID, targetWID = target.PID, target.WindowID
		args["pid"] = target.PID
		args["window_id"] = target.WindowID
		args["scope"] = "window"
		applyDeliveryMode(args, cfg, payload, false)
	} else {
		args["scope"] = "desktop"
	}

	if d.shouldHoldForeground(cfg, args["delivery_mode"]) {
		d.ensureSteadyForeground(ctx, client, targetPID, targetWID, false)
	}

	var (
		res *mcpToolResult
		err error
	)
	if len(keys) == 1 {
		args["key"] = keys[0]
		res, err = client.CallTool(ctx, "press_key", args)
	} else {
		args["keys"] = keys
		res, err = client.CallTool(ctx, "hotkey", args)
	}
	if err != nil {
		return nil, err
	}
	return d.wrapResult("shortcut", res), nil
}

func (d *CuaDriver) invokeSleepWait(ctx context.Context, payload map[string]any) (*CallResult, error) {
	dur := 1.0
	if raw, ok := payload["duration"]; ok && raw != nil {
		f, ok := coerceFloat(raw)
		if !ok || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
			return nil, fmt.Errorf("%w: wait duration must be a non-negative number (seconds)", ErrInvalidInput)
		}
		dur = f
	} else if raw, ok := payload["seconds"]; ok && raw != nil {
		f, ok := coerceFloat(raw)
		if !ok || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
			return nil, fmt.Errorf("%w: wait seconds must be a non-negative number (seconds)", ErrInvalidInput)
		}
		dur = f
	}
	if dur > 60 {
		dur = 60
	}
	if dur > 0 {
		timer := time.NewTimer(time.Duration(dur * float64(time.Second)))
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &CallResult{
		Platform: d.Platform(),
		Backend:  d.BackendName(),
		Action:   "wait",
		Text:     fmt.Sprintf("Waited %.2fs", dur),
	}, nil
}

func (d *CuaDriver) invokeConditionWait(ctx context.Context, client *MCPStdioClient, payload map[string]any) (*CallResult, error) {
	cond := strings.ToLower(payloadString(payload, "condition"))
	timeoutSec := 10.0
	if raw, ok := payload["timeout"]; ok && raw != nil {
		if f, ok := coerceFloat(raw); ok && f > 0 {
			timeoutSec = f
		}
	}
	if timeoutSec > 60 {
		timeoutSec = 60
	}
	intervalSec := 0.25
	if raw, ok := payload["interval"]; ok && raw != nil {
		if f, ok := coerceFloat(raw); ok && f > 0 {
			intervalSec = f
		}
	}

	if cond == "active_window" || cond == "window_exists" {
		want := strings.ToLower(payloadString(payload, "window_name", "window", "text", "app"))
		if want == "" {
			return nil, fmt.Errorf("%w: wait condition %q requires 'window_name' or 'text'", ErrInvalidInput, cond)
		}
		deadline := time.Now().Add(time.Duration(timeoutSec * float64(time.Second)))
		for {
			winRes, err := client.CallTool(ctx, "list_windows", map[string]any{"session": cuaSessionLabel, "on_screen_only": true})
			if err == nil && winRes != nil && !winRes.IsError {
				for _, w := range parseCuaWindows(winRes.StructuredContent) {
					if strings.Contains(strings.ToLower(w.Title), want) || strings.Contains(strings.ToLower(w.AppName), want) {
						return &CallResult{
							Platform: d.Platform(),
							Backend:  d.BackendName(),
							Action:   "wait",
							Text:     fmt.Sprintf("Window matched: %s (%s, pid=%d, window_id=%d)", w.Title, w.AppName, w.PID, w.WindowID),
							Data: map[string]any{
								"pid":       w.PID,
								"window_id": w.WindowID,
								"app_name":  w.AppName,
								"title":     w.Title,
							},
						}, nil
					}
				}
			}
			if time.Now().After(deadline) {
				return &CallResult{
					Platform: d.Platform(),
					Backend:  d.BackendName(),
					Action:   "wait",
					Text:     fmt.Sprintf("Timed out after %.1fs waiting for window %q", timeoutSec, want),
					IsError:  true,
				}, nil
			}
			select {
			case <-time.After(time.Duration(intervalSec * float64(time.Second))):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}

	// Element / text conditions delegate cleanly to verify_state on the resolved window.
	text := payloadString(payload, "text")
	if text == "" {
		return nil, fmt.Errorf("%w: wait condition %q requires 'text'", ErrInvalidInput, cond)
	}
	target, _, err := d.resolveWindowForObservation(ctx, client, payload)
	if err != nil {
		return nil, err
	}
	elemCheck := map[string]any{
		"selector": map[string]any{"label_contains": text},
		"exists":   true,
	}
	if cond == "element_enabled" {
		elemCheck["enabled"] = true
	}
	timeoutMs := int(timeoutSec * 1000)
	if timeoutMs > 10000 {
		timeoutMs = 10000
	}
	res, err := client.CallTool(ctx, "verify_state", map[string]any{
		"session":    cuaSessionLabel,
		"pid":        target.PID,
		"window_id":  target.WindowID,
		"timeout_ms": timeoutMs,
		"expect":     []map[string]any{{"element": elemCheck}},
	})
	if err != nil {
		return nil, err
	}
	return d.wrapResult("wait", res), nil
}

func (d *CuaDriver) invokeClipboard(ctx context.Context, client *MCPStdioClient, payload map[string]any) (*CallResult, error) {
	mode := strings.ToLower(payloadString(payload, "mode"))
	if mode == "" {
		mode = "get"
	}
	switch mode {
	case "get":
		res, err := client.CallTool(ctx, "clipboard_read", map[string]any{
			"session":      cuaSessionLabel,
			"include_text": true,
		})
		if err != nil {
			return nil, err
		}
		return d.wrapResult("clipboard", res), nil
	case "set":
		args := map[string]any{"session": cuaSessionLabel}
		if imgPath := payloadString(payload, "image_path"); imgPath != "" {
			args["image_path"] = imgPath
		} else if filePath := payloadString(payload, "file_path"); filePath != "" {
			args["file_path"] = filePath
		} else if text, ok := payloadRawString(payload, "text"); ok {
			args["text"] = text
		} else {
			return nil, fmt.Errorf("%w: clipboard mode='set' requires 'text', 'image_path', or 'file_path'", ErrInvalidInput)
		}
		res, err := client.CallTool(ctx, "clipboard_write", args)
		if err != nil {
			return nil, err
		}
		return d.wrapResult("clipboard", res), nil
	default:
		return nil, fmt.Errorf("%w: clipboard mode must be 'get' or 'set'", ErrInvalidInput)
	}
}

func (d *CuaDriver) invokeMultiSelect(ctx context.Context, client *MCPStdioClient, cfg Config, payload map[string]any) (*CallResult, error) {
	pressCtrl := true
	if raw, ok := payload["press_ctrl"]; ok && raw != nil {
		if b, ok := coerceBool(raw); ok {
			pressCtrl = b
		}
	}
	steps := make([]map[string]any, 0, 8)
	if raw, ok := payload["labels"]; ok && raw != nil {
		labels, ok := coerceIntSlice(raw)
		if !ok || len(labels) == 0 {
			return nil, fmt.Errorf("%w: multi_select labels must be a non-empty list of integers", ErrInvalidInput)
		}
		snap := d.getLastSnap()
		if snap.SnapshotID == "" {
			return nil, fmt.Errorf("%w: no active window snapshot for label resolution; run 'snapshot' first", ErrInvalidInput)
		}
		for i, lbl := range labels {
			stepArgs := map[string]any{"element_token": fmt.Sprintf("%s:%d", snap.SnapshotID, lbl)}
			if pressCtrl && i > 0 {
				stepArgs["modifier"] = []string{"ctrl"}
			}
			steps = append(steps, map[string]any{"tool": "click", "args": stepArgs})
		}
	}
	if raw, ok := payload["locs"]; ok && raw != nil {
		arr, err := coerceJSONArray(raw, "locs")
		if err != nil {
			return nil, err
		}
		for i, item := range arr {
			pair, err := coerceIntPair(item)
			if err != nil {
				return nil, err
			}
			stepArgs := map[string]any{"x": pair[0], "y": pair[1]}
			if !hasExplicitWindowRef(payload) {
				stepArgs["scope"] = "desktop"
			}
			if pressCtrl && i > 0 {
				stepArgs["modifier"] = []string{"ctrl"}
			}
			steps = append(steps, map[string]any{"tool": "click", "args": stepArgs})
		}
	}
	if len(steps) == 0 {
		return nil, fmt.Errorf("%w: multi_select requires 'labels' or 'locs'", ErrInvalidInput)
	}
	batchPayload := cloneMap(payload)
	batchPayload["steps"] = toAnySlice(steps)
	res, err := d.invokeSteps(ctx, client, cfg, batchPayload)
	if err != nil {
		return nil, err
	}
	res.Action = "multi_select"
	return res, nil
}

func (d *CuaDriver) invokeMultiEdit(ctx context.Context, client *MCPStdioClient, cfg Config, payload map[string]any) (*CallResult, error) {
	steps := make([]map[string]any, 0, 8)
	if raw, ok := payload["labels"]; ok && raw != nil {
		arr, err := coerceJSONArray(raw, "labels")
		if err != nil {
			return nil, err
		}
		snap := d.getLastSnap()
		if snap.SnapshotID == "" {
			return nil, fmt.Errorf("%w: no active window snapshot for label resolution; run 'snapshot' first", ErrInvalidInput)
		}
		for _, entry := range arr {
			pair, ok := entry.([]any)
			if !ok || len(pair) != 2 {
				return nil, fmt.Errorf("%w: each multi_edit labels item must be [label, text]", ErrInvalidInput)
			}
			lbl, ok := coerceInt(pair[0])
			if !ok {
				return nil, fmt.Errorf("%w: multi_edit label must be an integer", ErrInvalidInput)
			}
			steps = append(steps, map[string]any{
				"tool": "set_value",
				"args": map[string]any{
					"element_token": fmt.Sprintf("%s:%d", snap.SnapshotID, lbl),
					"value":         fmt.Sprint(pair[1]),
				},
			})
		}
	}
	if raw, ok := payload["locs"]; ok && raw != nil {
		arr, err := coerceJSONArray(raw, "locs")
		if err != nil {
			return nil, err
		}
		for _, entry := range arr {
			triple, ok := entry.([]any)
			if !ok || len(triple) != 3 {
				return nil, fmt.Errorf("%w: each multi_edit locs item must be [x, y, text]", ErrInvalidInput)
			}
			x, okX := coerceInt(triple[0])
			y, okY := coerceInt(triple[1])
			if !okX || !okY {
				return nil, fmt.Errorf("%w: multi_edit loc coordinates must be integers", ErrInvalidInput)
			}
			stepArgs := map[string]any{"x": x, "y": y, "text": fmt.Sprint(triple[2])}
			if !hasExplicitWindowRef(payload) {
				stepArgs["scope"] = "desktop"
			}
			steps = append(steps, map[string]any{"tool": "type_text", "args": stepArgs})
		}
	}
	if len(steps) == 0 {
		return nil, fmt.Errorf("%w: multi_edit requires 'labels' or 'locs'", ErrInvalidInput)
	}
	batchPayload := cloneMap(payload)
	batchPayload["steps"] = toAnySlice(steps)
	res, err := d.invokeSteps(ctx, client, cfg, batchPayload)
	if err != nil {
		return nil, err
	}
	res.Action = "multi_edit"
	return res, nil
}

func (d *CuaDriver) invokeSteps(ctx context.Context, client *MCPStdioClient, cfg Config, payload map[string]any) (*CallResult, error) {
	steps, err := ValidateBatchSteps(payload["steps"], nil)
	if err != nil {
		return nil, err
	}

	// Expand any convenient Astrorder `label` field inside step args into `element_token`.
	snap := d.getLastSnap()
	expanded := make([]map[string]any, 0, len(steps))
	for _, s := range steps {
		sc := cloneMap(s)
		if args, ok := sc["args"].(map[string]any); ok {
			ac := cloneMap(args)
			if rawLbl, hasLbl := ac["label"]; hasLbl && ac["element_token"] == nil {
				if lbl, ok := coerceInt(rawLbl); ok && snap.SnapshotID != "" {
					ac["element_token"] = fmt.Sprintf("%s:%d", snap.SnapshotID, lbl)
					delete(ac, "label")
				}
			}
			sc["args"] = ac
		}
		expanded = append(expanded, sc)
	}

	args := map[string]any{
		"session": cuaSessionLabel,
		"steps":   expanded,
	}
	var targetPID, targetWID int
	if rawPID, ok := payload["pid"]; ok && rawPID != nil {
		if pid, ok := coerceInt(rawPID); ok && pid > 0 {
			args["pid"] = pid
			targetPID = pid
		}
	}
	if rawWin, ok := payload["window_id"]; ok && rawWin != nil {
		if wid, ok := coerceInt(rawWin); ok && wid > 0 {
			args["window_id"] = wid
			targetWID = wid
		}
	}
	if app := payloadString(payload, "app"); app != "" {
		args["app"] = app
	}
	if win := payloadString(payload, "window"); win != "" {
		args["window"] = win
	}
	dm := effectiveDeliveryMode(cfg, payload)
	if dm != "" {
		args["delivery_mode"] = dm
	}
	if rawFB, ok := payload["foreground_fallback"]; ok && rawFB != nil {
		if b, ok := coerceBool(rawFB); ok {
			args["foreground_fallback"] = b
		}
	}
	if rawDelay, ok := payload["delay_ms"]; ok && rawDelay != nil {
		if n, ok := coerceInt(rawDelay); ok && n >= 0 {
			if n > 2000 {
				n = 2000
			}
			args["delay_ms"] = n
		}
	}
	if rawObs, ok := payload["observe"]; ok && rawObs != nil {
		switch v := rawObs.(type) {
		case map[string]any:
			obs := cloneMap(v)
			if inc, _ := obs["include_screenshot"].(bool); inc && obs["max_image_dimension"] == nil {
				obs["max_image_dimension"] = 0
			}
			args["observe"] = obs
		case bool:
			if v {
				args["observe"] = map[string]any{}
			}
		case string:
			trimmed := strings.TrimSpace(v)
			if strings.HasPrefix(trimmed, "{") {
				var parsed map[string]any
				if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
					if inc, _ := parsed["include_screenshot"].(bool); inc && parsed["max_image_dimension"] == nil {
						parsed["max_image_dimension"] = 0
					}
					args["observe"] = parsed
				}
			} else if b, ok := coerceBool(trimmed); ok && b {
				args["observe"] = map[string]any{}
			}
		}
	}

	// Steady foreground hold: when a batch executes in foreground mode (or always_foreground policy),
	// activate the target window ONCE via bring_to_front so cua-driver's per-step restore becomes a
	// no-op instead of flashing the target window in and out on every single click/drag!
	if d.shouldHoldForeground(cfg, dm) {
		if targetPID == 0 && (payloadString(payload, "app") != "" || payloadString(payload, "window") != "") {
			if resolved, _, rErr := d.resolveWindowForObservation(ctx, client, payload); rErr == nil {
				targetPID, targetWID = resolved.PID, resolved.WindowID
			}
		}
		d.ensureSteadyForeground(ctx, client, targetPID, targetWID, true)
	}

	res, err := client.CallTool(ctx, "run_steps", args)
	if err != nil {
		return nil, err
	}
	d.updateSnapFromStructured(res.StructuredContent, cuaWindowRecord{
		PID:      snap.PID,
		WindowID: snap.WindowID,
		AppName:  snap.AppName,
		Title:    snap.Title,
		Bounds:   snap.Bounds,
	})
	return d.wrapResult("steps", res), nil
}

func (d *CuaDriver) shouldHoldForeground(cfg Config, deliveryMode any) bool {
	if cfg.ForegroundPolicy == ForegroundPolicyStrictBackground {
		return false
	}
	if cfg.ForegroundPolicy == ForegroundPolicyAlways {
		return true
	}
	// Default ForegroundPolicyAutoHold: hold steady foreground whenever foreground delivery is requested.
	if s, ok := deliveryMode.(string); ok && strings.EqualFold(s, "foreground") {
		return true
	}
	return false
}

func (d *CuaDriver) resolveElementToken(payload map[string]any) (string, bool, error) {
	if tok := payloadString(payload, "element_token"); tok != "" {
		return tok, true, nil
	}
	if raw, ok := payload["label"]; ok && raw != nil {
		lbl, ok := coerceInt(raw)
		if !ok {
			return "", false, fmt.Errorf("%w: label must be an integer", ErrInvalidInput)
		}
		snap := d.getLastSnap()
		if snap.SnapshotID == "" {
			return "", false, fmt.Errorf("%w: no active window snapshot for label %d; run 'snapshot' first", ErrInvalidInput, lbl)
		}
		return fmt.Sprintf("%s:%d", snap.SnapshotID, lbl), true, nil
	}
	return "", false, nil
}

func (d *CuaDriver) applyPointerScope(ctx context.Context, client *MCPStdioClient, cfg Config, args map[string]any, payload map[string]any) error {
	explicitScope := strings.ToLower(payloadString(payload, "scope"))
	if explicitScope == "desktop" && !hasExplicitWindowRef(payload) {
		args["scope"] = "desktop"
		return nil
	}
	if hasExplicitWindowRef(payload) || explicitScope == "window" {
		target, _, err := d.resolveWindowForObservation(ctx, client, payload)
		if err != nil {
			return err
		}
		args["pid"] = target.PID
		args["window_id"] = target.WindowID
		args["scope"] = "window"
		applyDeliveryMode(args, cfg, payload, false)
		return nil
	}
	args["scope"] = "desktop"
	return nil
}

func (d *CuaDriver) resolveWindowForObservation(ctx context.Context, client *MCPStdioClient, payload map[string]any) (cuaWindowRecord, string, error) {
	pid, hasPID := 0, false
	if rawPID, ok := payload["pid"]; ok && rawPID != nil {
		if n, ok := coerceInt(rawPID); ok && n > 0 {
			pid, hasPID = n, true
		}
	}
	wid, hasWID := 0, false
	if rawWID, ok := payload["window_id"]; ok && rawWID != nil {
		if n, ok := coerceInt(rawWID); ok && n > 0 {
			wid, hasWID = n, true
		}
	}
	appFilter := payloadString(payload, "app", "name")
	winFilter := payloadString(payload, "window", "window_name")

	if hasPID && hasWID {
		return cuaWindowRecord{PID: pid, WindowID: wid}, "", nil
	}

	// If scope=window was explicitly requested with no filter, reuse cached snapshot window if present.
	if !hasPID && !hasWID && appFilter == "" && winFilter == "" && strings.EqualFold(payloadString(payload, "scope"), "window") {
		if snap := d.getLastSnap(); snap.PID > 0 && snap.WindowID > 0 {
			return cuaWindowRecord{
				PID:      snap.PID,
				WindowID: snap.WindowID,
				AppName:  snap.AppName,
				Title:    snap.Title,
				Bounds:   snap.Bounds,
			}, "", nil
		}
	}

	listArgs := map[string]any{"session": cuaSessionLabel}
	if hasPID {
		listArgs["pid"] = pid
	} else if appFilter != "" {
		listArgs["app"] = appFilter
	} else {
		listArgs["on_screen_only"] = true
	}

	listRes, err := client.CallTool(ctx, "list_windows", listArgs)
	if err != nil {
		return cuaWindowRecord{}, "", err
	}
	wins := parseCuaWindows(listRes.StructuredContent)

	// If app filter returned nothing, retry unfiltered so users can pass a window title in --name/--app.
	if len(wins) == 0 && appFilter != "" {
		allRes, allErr := client.CallTool(ctx, "list_windows", map[string]any{"session": cuaSessionLabel})
		if allErr == nil && allRes != nil {
			allWins := parseCuaWindows(allRes.StructuredContent)
			needle := strings.ToLower(appFilter)
			for _, w := range allWins {
				if strings.Contains(strings.ToLower(w.Title), needle) || strings.Contains(strings.ToLower(w.AppName), needle) {
					wins = append(wins, w)
				}
			}
		}
	}

	if winFilter != "" {
		needle := strings.ToLower(winFilter)
		filtered := make([]cuaWindowRecord, 0, len(wins))
		for _, w := range wins {
			if strings.Contains(strings.ToLower(w.Title), needle) {
				filtered = append(filtered, w)
			}
		}
		if len(filtered) > 0 {
			wins = filtered
		}
	}

	if len(wins) == 0 {
		return cuaWindowRecord{}, "", fmt.Errorf("未找到匹配的桌面窗口（app=%q window=%q pid=%d）", appFilter, winFilter, pid)
	}

	best := selectBestWindow(wins)
	summary := ""
	if !hasPID && !hasWID && appFilter == "" && winFilter == "" {
		summary = formatVisibleWindowsHint(wins, 10)
	}
	return best, summary, nil
}

func (d *CuaDriver) updateSnapFromStructured(raw json.RawMessage, fallback cuaWindowRecord) {
	if len(raw) == 0 {
		return
	}
	type snapPayload struct {
		SnapshotID   string    `json:"snapshot_id"`
		PID          int       `json:"pid"`
		WindowID     int       `json:"window_id"`
		AppName      string    `json:"app_name"`
		WindowTitle  string    `json:"window_title"`
		WindowBounds cuaBounds `json:"window_bounds"`
	}
	var sc struct {
		snapPayload
		Observe     *snapPayload `json:"observe"`
		Observation *struct {
			State *snapPayload `json:"state"`
		} `json:"observation"`
	}
	if err := json.Unmarshal(raw, &sc); err != nil {
		return
	}
	if sc.SnapshotID == "" && sc.Observation != nil && sc.Observation.State != nil {
		sc.snapPayload = *sc.Observation.State
	} else if sc.SnapshotID == "" && sc.Observe != nil {
		sc.snapPayload = *sc.Observe
	}
	if sc.SnapshotID == "" && sc.PID == 0 && sc.WindowID == 0 {
		return
	}
	prev := d.getLastSnap()
	next := cuaSnapshotState{
		SnapshotID: sc.SnapshotID,
		PID:        sc.PID,
		WindowID:   sc.WindowID,
		AppName:    sc.AppName,
		Title:      sc.WindowTitle,
		Bounds:     sc.WindowBounds,
	}
	if next.PID == 0 {
		next.PID = fallback.PID
	}
	if next.WindowID == 0 {
		next.WindowID = fallback.WindowID
	}
	if next.AppName == "" {
		next.AppName = fallback.AppName
	}
	if next.Title == "" {
		next.Title = fallback.Title
	}
	if next.Bounds.Width == 0 {
		next.Bounds = fallback.Bounds
	}
	if next.SnapshotID == "" && prev.PID == next.PID && prev.WindowID == next.WindowID {
		next.SnapshotID = prev.SnapshotID
	}
	d.setLastSnap(next)
}

func (d *CuaDriver) updateSnapFromLaunch(raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var sc struct {
		PID     int               `json:"pid"`
		Name    string            `json:"name"`
		Windows []cuaWindowRecord `json:"windows"`
	}
	if err := json.Unmarshal(raw, &sc); err != nil {
		return
	}
	if len(sc.Windows) > 0 {
		w := selectBestWindow(sc.Windows)
		if w.PID == 0 {
			w.PID = sc.PID
		}
		if w.AppName == "" {
			w.AppName = sc.Name
		}
		d.setLastSnap(cuaSnapshotState{
			PID:      w.PID,
			WindowID: w.WindowID,
			AppName:  w.AppName,
			Title:    w.Title,
			Bounds:   w.Bounds,
		})
	} else if sc.PID > 0 {
		d.setLastSnap(cuaSnapshotState{
			PID:     sc.PID,
			AppName: sc.Name,
		})
	}
}

func buildCuaCommand(cfg Config) (CommandSpec, error) {
	bin, err := resolveCuaBinary(cfg.CuaCommand)
	if err != nil {
		return CommandSpec{}, err
	}
	args := []string{"mcp"}
	// On Windows and Linux, run direct in-process runtime so Astrorder controls the lifecycle
	// cleanly and never hits version mismatch with a stale system-wide named-pipe daemon.
	if runtime.GOOS == "windows" || runtime.GOOS == "linux" {
		args = []string{"mcp", "--direct"}
	}
	return CommandSpec{
		Command: bin,
		Args:    args,
	}, nil
}

// resolveCuaBinary locates the native cua-driver executable from explicit config, PATH,
// or official platform installation directories.
func resolveCuaBinary(configured string) (string, error) {
	raw := strings.TrimSpace(configured)
	if raw == "" {
		raw = DefaultCuaCommand
	}
	if strings.ContainsAny(raw, `/\`) {
		if info, err := os.Stat(raw); err == nil && !info.IsDir() {
			return raw, nil
		}
		return "", fmt.Errorf("未找到指定的 cua-driver 可执行文件：%q", raw)
	}
	if found, err := exec.LookPath(raw); err == nil && found != "" {
		return found, nil
	}

	candidates := make([]string, 0, 8)
	home, _ := os.UserHomeDir()
	if runtime.GOOS == "windows" {
		if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
			candidates = append(candidates,
				filepath.Join(localAppData, "Programs", "Cua", "cua-driver", "bin", "cua-driver.exe"),
			)
		}
		if home != "" {
			candidates = append(candidates,
				filepath.Join(home, ".cua-driver", "packages", "current", "cua-driver.exe"),
				filepath.Join(home, ".local", "bin", "cua-driver.exe"),
			)
			if rel := latestCuaReleaseBinary(filepath.Join(home, ".cua-driver", "packages", "releases"), "cua-driver.exe"); rel != "" {
				candidates = append(candidates, rel)
			}
		}
	} else {
		if home != "" {
			candidates = append(candidates,
				filepath.Join(home, ".local", "bin", "cua-driver"),
				filepath.Join(home, ".cua-driver", "packages", "current", "cua-driver"),
			)
			if rel := latestCuaReleaseBinary(filepath.Join(home, ".cua-driver", "packages", "releases"), "cua-driver"); rel != "" {
				candidates = append(candidates, rel)
			}
		}
		candidates = append(candidates, "/opt/homebrew/bin/cua-driver", "/usr/local/bin/cua-driver")
	}

	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c, nil
		}
	}

	installHint := "irm https://cua.ai/driver/install.ps1 | iex"
	if runtime.GOOS != "windows" {
		installHint = "/bin/bash -c \"$(curl -fsSL https://cua.ai/driver/install.sh)\""
	}
	return "", fmt.Errorf("未找到 cua-driver（%q）；可运行 `%s` 安装，或在电脑控制设置中指定 cua-driver 路径（或切换为 windows-mcp）", raw, installHint)
}

func latestCuaReleaseBinary(releasesDir, binName string) string {
	entries, err := os.ReadDir(releasesDir)
	if err != nil {
		return ""
	}
	type cand struct {
		ver  [3]int
		name string
		path string
	}
	var found []cand
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		p := filepath.Join(releasesDir, entry.Name(), binName)
		if info, err := os.Stat(p); err != nil || info.IsDir() {
			continue
		}
		found = append(found, cand{
			ver:  parseLeadingSemver(entry.Name()),
			name: entry.Name(),
			path: p,
		})
	}
	if len(found) == 0 {
		return ""
	}
	sort.Slice(found, func(i, j int) bool {
		for k := 0; k < 3; k++ {
			if found[i].ver[k] != found[j].ver[k] {
				return found[i].ver[k] > found[j].ver[k]
			}
		}
		return found[i].name > found[j].name
	})
	return found[0].path
}

func parseLeadingSemver(name string) [3]int {
	var out [3]int
	trimmed := strings.TrimPrefix(name, "v")
	if idx := strings.IndexByte(trimmed, '-'); idx >= 0 {
		trimmed = trimmed[:idx]
	}
	parts := strings.Split(trimmed, ".")
	for i := 0; i < 3 && i < len(parts); i++ {
		if n, err := strconv.Atoi(parts[i]); err == nil {
			out[i] = n
		}
	}
	return out
}

func hasExplicitWindowRef(payload map[string]any) bool {
	if raw, ok := payload["pid"]; ok && raw != nil {
		if n, ok := coerceInt(raw); ok && n > 0 {
			return true
		}
	}
	if raw, ok := payload["window_id"]; ok && raw != nil {
		if n, ok := coerceInt(raw); ok && n > 0 {
			return true
		}
	}
	if payloadString(payload, "app", "window", "window_name") != "" {
		return true
	}
	return false
}

func normalizeDeliveryMode(payload map[string]any) string {
	if dm := strings.ToLower(payloadString(payload, "delivery_mode", "delivery")); dm == "background" || dm == "foreground" {
		return dm
	}
	if payloadBool(payload, "foreground") {
		return "foreground"
	}
	return ""
}

func effectiveDeliveryMode(cfg Config, payload map[string]any) string {
	if dm := normalizeDeliveryMode(payload); dm != "" {
		return dm
	}
	if cfg.ForegroundPolicy == ForegroundPolicyAlways {
		return "foreground"
	}
	return ""
}

func applyDeliveryMode(args map[string]any, cfg Config, payload map[string]any, desktopScope bool) {
	if desktopScope {
		return
	}
	if dm := effectiveDeliveryMode(cfg, payload); dm != "" {
		args["delivery_mode"] = dm
	}
}

func parseCuaWindows(raw json.RawMessage) []cuaWindowRecord {
	if len(raw) == 0 {
		return nil
	}
	var wrapped struct {
		Windows []cuaWindowRecord `json:"windows"`
	}
	if err := json.Unmarshal(raw, &wrapped); err == nil && len(wrapped.Windows) > 0 {
		return wrapped.Windows
	}
	var direct []cuaWindowRecord
	if err := json.Unmarshal(raw, &direct); err == nil && len(direct) > 0 {
		return direct
	}
	return nil
}

func selectBestWindow(wins []cuaWindowRecord) cuaWindowRecord {
	bestIdx := 0
	bestScore := math.MinInt32
	for i, w := range wins {
		score := 0
		if w.IsOnScreen && !w.Minimized {
			score += 10000
		} else if !w.Minimized {
			score += 5000
		}
		if w.Bounds.Width > 50 && w.Bounds.Height > 50 {
			score += 1000
		}
		if w.ZIndex != nil {
			score += *w.ZIndex
		}
		if score > bestScore {
			bestScore = score
			bestIdx = i
		}
	}
	return wins[bestIdx]
}

func formatVisibleWindowsHint(wins []cuaWindowRecord, maxItems int) string {
	if len(wins) == 0 {
		return ""
	}
	limit := len(wins)
	if limit > maxItems {
		limit = maxItems
	}
	var sb strings.Builder
	sb.WriteString("其他可见窗口（可用 --pid / --window-id 或 --app 定向后台操控）：")
	for i := 0; i < limit; i++ {
		w := wins[i]
		sb.WriteString(fmt.Sprintf("\n- %s (pid=%d, window_id=%d) %q", w.AppName, w.PID, w.WindowID, w.Title))
	}
	return sb.String()
}

func parseCuaKeyCombo(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	replacer := strings.NewReplacer(" ", "", "-", "+")
	parts := strings.Split(strings.ToLower(replacer.Replace(trimmed)), "+")
	var mods []string
	var keys []string
	for _, part := range parts {
		if part == "" {
			continue
		}
		switch part {
		case "control", "lctrl", "rctrl", "ctrl":
			mods = append(mods, "ctrl")
		case "shift", "lshift", "rshift":
			mods = append(mods, "shift")
		case "menu", "option", "lalt", "ralt", "alt":
			mods = append(mods, "alt")
		case "windows", "super", "meta", "lwin", "rwin", "win", "cmd", "command":
			if runtime.GOOS == "darwin" {
				mods = append(mods, "cmd")
			} else {
				mods = append(mods, "win")
			}
		case "enter", "return":
			keys = append(keys, "return")
		case "esc", "escape":
			keys = append(keys, "escape")
		case "del", "delete":
			keys = append(keys, "delete")
		case "pgup", "page_up", "pageup":
			keys = append(keys, "pageup")
		case "pgdn", "page_down", "pagedown":
			keys = append(keys, "pagedown")
		default:
			keys = append(keys, part)
		}
	}
	return append(mods, keys...)
}

func parseArgsList(raw any) []string {
	switch v := raw.(type) {
	case []string:
		return append([]string(nil), v...)
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			out = append(out, fmt.Sprint(item))
		}
		return out
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return nil
		}
		if strings.HasPrefix(trimmed, "[") {
			var parsed []string
			if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
				return parsed
			}
		}
		return strings.Fields(trimmed)
	default:
		return nil
	}
}

func cropCallResultImages(res *CallResult, rawRegion any) error {
	if res == nil || len(res.Images) == 0 {
		return nil
	}
	quad, err := coerceIntQuad(rawRegion)
	if err != nil {
		return err
	}
	for i := range res.Images {
		rawBytes, err := base64.StdEncoding.DecodeString(res.Images[i].DataBase64)
		if err != nil {
			continue
		}
		img, _, err := image.Decode(bytes.NewReader(rawBytes))
		if err != nil {
			continue
		}
		bounds := img.Bounds()
		rect := image.Rect(quad[0], quad[1], quad[2], quad[3]).Intersect(bounds)
		if rect.Empty() {
			return fmt.Errorf("%w: region %v is outside captured image bounds %v", ErrInvalidInput, quad, bounds)
		}
		type subImager interface {
			SubImage(r image.Rectangle) image.Image
		}
		si, ok := img.(subImager)
		if !ok {
			continue
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, si.SubImage(rect)); err != nil {
			continue
		}
		res.Images[i].MimeType = "image/png"
		res.Images[i].DataBase64 = base64.StdEncoding.EncodeToString(buf.Bytes())
	}
	return nil
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

func cloneMap(src map[string]any) map[string]any {
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func toAnySlice(items []map[string]any) []any {
	out := make([]any, len(items))
	for i, item := range items {
		out[i] = item
	}
	return out
}

var _ = errors.Is
