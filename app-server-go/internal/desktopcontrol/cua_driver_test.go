package desktopcontrol

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// TestCuaHelperProcess emulates trycua/cua (`cua-driver mcp`) over stdio JSON-RPC 2.0.
func TestCuaHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_CUADRIVER_HELPER") != "1" {
		return
	}
	defer os.Exit(0)

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64*1024), 4<<20)
	enc := json.NewEncoder(os.Stdout)

	makePNG := func(w, h int) string {
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				img.Set(x, y, color.RGBA{R: 20, G: 120, B: 220, A: 255})
			}
		}
		var buf bytes.Buffer
		_ = png.Encode(&buf, img)
		return base64.StdEncoding.EncodeToString(buf.Bytes())
	}

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal([]byte(line), &req); err != nil || len(req.ID) == 0 {
			continue
		}
		switch req.Method {
		case "initialize":
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"protocolVersion": mcpProtocolVersion,
					"capabilities":    map[string]any{"tools": map[string]any{}},
					"serverInfo":      map[string]any{"name": "cua-driver", "version": "0.76.3-mock"},
				},
			})
		case "tools/call":
			var params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &params)
			argsJSON, _ := json.Marshal(params.Arguments)

			switch params.Name {
			case "get_screen_size":
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result": map[string]any{
						"content":           []map[string]any{{"type": "text", "text": "✅ Main display: 2560x1440 pixels @ 1x"}},
						"structuredContent": map[string]any{"width": 2560, "height": 1440, "scale_factor": 1.0},
					},
				})
			case "list_windows":
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result": map[string]any{
						"content": []map[string]any{{"type": "text", "text": "✅ Found 1 window(s)\n- mspaint.exe (pid 4242) \"Paint\" [window_id: 9001]"}},
						"structuredContent": map[string]any{
							"windows": []map[string]any{
								{
									"window_id":    9001,
									"pid":          4242,
									"app_name":     "mspaint.exe",
									"title":        "Untitled - Paint",
									"bounds":       map[string]any{"x": 100, "y": 80, "width": 1200, "height": 900},
									"z_index":      10,
									"is_on_screen": true,
									"minimized":    false,
								},
							},
						},
					},
				})
			case "get_window_state":
				content := []map[string]any{
					{"type": "text", "text": fmt.Sprintf("window_id=9001 pid=4242 snapshot_id=s0000002a args=%s\n- [7] Button \"Brush\"", string(argsJSON))},
				}
				if inc, ok := params.Arguments["include_screenshot"].(bool); ok && inc {
					content = append(content, map[string]any{
						"type":     "image",
						"mimeType": "image/png",
						"data":     makePNG(120, 80),
					})
				}
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result": map[string]any{
						"content": content,
						"structuredContent": map[string]any{
							"snapshot_id":   "s0000002a",
							"pid":           4242,
							"window_id":     9001,
							"app_name":      "mspaint.exe",
							"window_title":  "Untitled - Paint",
							"window_bounds": map[string]any{"x": 100, "y": 80, "width": 1200, "height": 900},
						},
					},
				})
			case "get_desktop_state":
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result": map[string]any{
						"content": []map[string]any{
							{"type": "text", "text": "desktop capture 200x100"},
							{"type": "image", "mimeType": "image/png", "data": makePNG(200, 100)},
						},
					},
				})
			case "launch_app":
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result": map[string]any{
						"content": []map[string]any{{"type": "text", "text": "launched " + string(argsJSON)}},
						"structuredContent": map[string]any{
							"pid":  4242,
							"name": "mspaint.exe",
							"windows": []map[string]any{
								{
									"window_id":    9001,
									"pid":          4242,
									"app_name":     "mspaint.exe",
									"title":        "Untitled - Paint",
									"bounds":       map[string]any{"x": 100, "y": 80, "width": 1200, "height": 900},
									"is_on_screen": true,
								},
							},
						},
					},
				})
			default:
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result": map[string]any{
						"content": []map[string]any{{"type": "text", "text": fmt.Sprintf("%s:%s", params.Name, string(argsJSON))}},
					},
				})
			}
		}
	}
}

func newMockCuaDriver(t *testing.T, readCfg func(context.Context) Config) *CuaDriver {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	drv := NewCuaDriver(readCfg)
	drv.commandBuilder = func(cfg Config) (CommandSpec, error) {
		return CommandSpec{
			Command: exe,
			Args:    []string{"-test.run=TestCuaHelperProcess", "--", cfg.CuaCommand},
			Env:     []string{"GO_WANT_CUADRIVER_HELPER=1"},
		}, nil
	}
	t.Cleanup(func() {
		_ = drv.Close(context.Background())
	})
	return drv
}

func TestCuaDriverRoundTripBackgroundAndBatchSteps(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	drv := newMockCuaDriver(t, func(context.Context) Config {
		cfg := DefaultConfig()
		cfg.Backend = BackendCuaDriver
		cfg.IdleTimeoutSec = 60
		return cfg
	})

	// TestConnection checks get_screen_size + list_windows.
	info, msg, err := drv.TestConnection(ctx, nil)
	if err != nil {
		t.Fatalf("TestConnection: %v", err)
	}
	if !info.Running || info.Backend != BackendCuaDriver || info.Version != "0.76.3-mock" || !strings.Contains(msg, "2560x1440") || !strings.Contains(msg, "1 个可见窗口") {
		t.Fatalf("unexpected TestConnection info=%+v msg=%q", info, msg)
	}

	// Snapshot caches snapshot_id so subsequent --label clicks resolve to <snapshot_id>:<label>.
	snapRes, err := drv.Invoke(ctx, "snapshot", map[string]any{"app": "Paint", "use_vision": true})
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(snapRes.Images) != 1 || !strings.Contains(snapRes.Text, "snapshot_id=s0000002a") {
		t.Fatalf("unexpected snapshot result: %+v", snapRes)
	}

	clickRes, err := drv.Invoke(ctx, "click", map[string]any{"label": 7})
	if err != nil {
		t.Fatalf("click by label: %v", err)
	}
	if !strings.Contains(clickRes.Text, `"element_token":"s0000002a:7"`) {
		t.Fatalf("expected resolved element_token, got %s", clickRes.Text)
	}

	// Window-scoped drag uses window coordinates and passes steps/duration_ms cleanly.
	dragRes, err := drv.Invoke(ctx, "move", map[string]any{
		"pid":         4242,
		"window_id":   9001,
		"drag":        true,
		"from_loc":    "120,200",
		"loc":         "340,260",
		"steps":       24,
		"duration_ms": 300,
	})
	if err != nil {
		t.Fatalf("drag: %v", err)
	}
	if !strings.HasPrefix(dragRes.Text, "drag:") || !strings.Contains(dragRes.Text, `"from_x":120`) || !strings.Contains(dragRes.Text, `"to_x":340`) || !strings.Contains(dragRes.Text, `"steps":24`) || !strings.Contains(dragRes.Text, `"scope":"window"`) {
		t.Fatalf("unexpected drag result: %s", dragRes.Text)
	}

	// Desktop screenshot with --region crops PNG accurately.
	shotRes, err := drv.Invoke(ctx, "screenshot", map[string]any{"region": "10,20,60,50"})
	if err != nil {
		t.Fatalf("screenshot crop: %v", err)
	}
	if len(shotRes.Images) != 1 {
		t.Fatalf("expected 1 cropped image, got %d", len(shotRes.Images))
	}
	rawImg, err := base64.StdEncoding.DecodeString(shotRes.Images[0].DataBase64)
	if err != nil {
		t.Fatalf("decode png: %v", err)
	}
	cfgImg, _, err := image.DecodeConfig(bytes.NewReader(rawImg))
	if err != nil || cfgImg.Width != 50 || cfgImg.Height != 30 {
		t.Fatalf("expected cropped 50x30 png, got %dx%d err=%v", cfgImg.Width, cfgImg.Height, err)
	}

	// Batch steps expand label -> element_token and forward to run_steps.
	stepsRes, err := drv.Invoke(ctx, "steps", map[string]any{
		"pid":       4242,
		"window_id": 9001,
		"steps":     `[{"tool":"click","args":{"label":7}},{"tool":"drag","args":{"from_x":10,"from_y":20,"to_x":80,"to_y":90}}]`,
	})
	if err != nil {
		t.Fatalf("steps: %v", err)
	}
	if !strings.HasPrefix(stepsRes.Text, "run_steps:") || !strings.Contains(stepsRes.Text, `"element_token":"s0000002a:7"`) {
		t.Fatalf("unexpected steps result: %s", stepsRes.Text)
	}

	// Single-key shortcut routes to press_key; modifier combo routes to hotkey.
	pkRes, err := drv.Invoke(ctx, "shortcut", map[string]any{"shortcut": "enter", "pid": 4242, "window_id": 9001})
	if err != nil || !strings.HasPrefix(pkRes.Text, "press_key:") || !strings.Contains(pkRes.Text, `"key":"return"`) {
		t.Fatalf("unexpected press_key result: res=%+v err=%v", pkRes, err)
	}
	hkRes, err := drv.Invoke(ctx, "shortcut", map[string]any{"shortcut": "ctrl+z", "pid": 4242, "window_id": 9001})
	if err != nil || !strings.HasPrefix(hkRes.Text, "hotkey:") || !strings.Contains(hkRes.Text, `["ctrl","z"]`) {
		t.Fatalf("unexpected hotkey result: res=%+v err=%v", hkRes, err)
	}

	// Steady foreground hold calls bring_to_front once before foreground steps so windows do not flicker.
	drv.supportsBringToFront = true
	fgStepsRes, err := drv.Invoke(ctx, "steps", map[string]any{
		"pid":           4242,
		"window_id":     9001,
		"delivery_mode": "foreground",
		"steps":         `[{"tool":"drag","args":{"from_x":10,"from_y":20,"to_x":80,"to_y":90}}]`,
	})
	if err != nil || !strings.HasPrefix(fgStepsRes.Text, "run_steps:") {
		t.Fatalf("foreground steps failed: res=%+v err=%v", fgStepsRes, err)
	}
	drv.stateMu.RLock()
	heldPID, heldHWND := drv.heldFrontPID, drv.heldFrontHWND
	drv.stateMu.RUnlock()
	if heldPID != 4242 || heldHWND != 9001 {
		t.Fatalf("expected steady foreground hold (4242, 9001), got (%d, %d)", heldPID, heldHWND)
	}
}

func TestRouterDriverAutoFallbackAndBatchSafety(t *testing.T) {
	ctx := context.Background()
	cfgValues := map[string]any{
		"backend":           BackendAuto,
		"mode":              ModeInteractive,
		"blocked_shortcuts": "alt+f4,win+r",
	}
	readCfg := func(context.Context) Config { return ParseConfig(cfgValues) }

	cua := newMockCuaDriver(t, readCfg)
	winMCP := newMockWindowsDriver(t, readCfg)
	router := NewRouterDriver(readCfg, cua, winMCP)
	t.Cleanup(func() { _ = router.Close(context.Background()) })

	// Auto mode prefers cua-driver when available.
	if got := router.Info(ctx).Backend; got != BackendCuaDriver {
		t.Fatalf("expected auto mode to select cua-driver, got %q", got)
	}

	// Explicit switch to windows-mcp routes to windows-mcp.
	cfgValues["backend"] = BackendWindowsMCP
	if got := router.Info(ctx).Backend; got != BackendWindowsMCP {
		t.Fatalf("expected explicit windows-mcp, got %q", got)
	}

	// When cua-driver is unavailable in auto mode, transparently fall back to windows-mcp.
	cfgValues["backend"] = BackendAuto
	cua.commandBuilder = func(Config) (CommandSpec, error) {
		return CommandSpec{}, errors.New("cua-driver not installed")
	}
	if got := router.Info(ctx).Backend; got != BackendWindowsMCP {
		t.Fatalf("expected auto fallback to windows-mcp, got %q", got)
	}

	// Restore cua-driver and test Service batch safety policies (tool allowlist + blocked shortcuts + read_only).
	cua = newMockCuaDriver(t, readCfg)
	router = NewRouterDriver(readCfg, cua, winMCP)
	svc := NewService(Options{
		ReadConfig: func(context.Context) (map[string]any, error) { return cfgValues, nil },
		Driver:     router,
	})

	// Disallowed tool in steps must be rejected before reaching driver.
	if _, err := svc.InvokeCapability(ctx, "steps", map[string]any{
		"steps": `[{"tool":"kill_app","args":{"pid":1}}]`,
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for kill_app in steps, got %v", err)
	}

	// Blocked shortcut inside steps must be rejected with ErrBlockedShortcut.
	if _, err := svc.InvokeCapability(ctx, "steps", map[string]any{
		"steps": `[{"tool":"hotkey","args":{"keys":["alt","f4"]}}]`,
	}); !errors.Is(err, ErrBlockedShortcut) {
		t.Fatalf("expected ErrBlockedShortcut for alt+f4 in steps, got %v", err)
	}

	// Read-only mode allows windows but blocks steps.
	cfgValues["mode"] = ModeReadOnly
	if _, err := svc.InvokeCapability(ctx, "windows", map[string]any{"on_screen_only": true}); err != nil {
		t.Fatalf("windows should succeed in read_only: %v", err)
	}
	if _, err := svc.InvokeCapability(ctx, "steps", map[string]any{
		"steps": `[{"tool":"click","args":{"x":10,"y":20}}]`,
	}); !errors.Is(err, ErrReadOnlyMode) {
		t.Fatalf("expected ErrReadOnlyMode for steps, got %v", err)
	}

	// Extension /test-connection honors draft backend override.
	testRec := httptest.NewRecorder()
	reqBody := bytes.NewBufferString(`{"values":{"backend":"cua-driver"}}`)
	svc.ServeExtension(testRec, httptest.NewRequest(http.MethodPost, "/test-connection", reqBody), "/test-connection")
	if testRec.Code != http.StatusOK || !strings.Contains(testRec.Body.String(), `"backend":"cua-driver"`) || !strings.Contains(testRec.Body.String(), `"ok":true`) {
		t.Fatalf("POST /test-connection code=%d body=%s", testRec.Code, testRec.Body.String())
	}
}
