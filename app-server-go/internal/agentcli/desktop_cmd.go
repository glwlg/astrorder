package agentcli

import (
	"errors"
	"os"
	"strings"
)

func buildDesktopCommand() *commandDefinition {
	setStrings := func(payload map[string]any, values map[string]any, mapping map[string]string) {
		for optKey, payloadKey := range mapping {
			if s, ok := values[optKey].(string); ok && strings.TrimSpace(s) != "" {
				payload[payloadKey] = s
			}
		}
	}
	setInts := func(payload map[string]any, values map[string]any, mapping map[string]string) {
		for optKey, payloadKey := range mapping {
			if v, ok := values[optKey]; ok && v != nil {
				payload[payloadKey] = v
			}
		}
	}
	windowTargetOptions := func() []optionDefinition {
		return []optionDefinition{
			{name: "pid", flags: []string{"--pid"}, metavar: "PID", kind: kindInteger, help: "Target window process ID (cua-driver window scope)"},
			{name: "window_id", flags: []string{"--window-id"}, metavar: "HWND", kind: kindInteger, help: "Target window handle HWND (paired with --pid)"},
			{name: "app", flags: []string{"--app"}, metavar: "NAME", kind: kindString, help: "Target app name (resolves window in background)"},
			{name: "window", flags: []string{"--window"}, metavar: "TITLE", kind: kindString, help: "Target window title substring"},
		}
	}
	deliveryOptions := func() []optionDefinition {
		return []optionDefinition{
			{name: "delivery", flags: []string{"--delivery", "--delivery-mode"}, metavar: "MODE", kind: kindString, help: "background (default) | foreground"},
			{name: "foreground", flags: []string{"--foreground"}, kind: kindBool, help: "Shorthand for --delivery foreground"},
			{name: "scope", flags: []string{"--scope"}, metavar: "SCOPE", kind: kindString, help: "window | desktop"},
		}
	}
	applyWindowAndDelivery := func(payload map[string]any, values map[string]any) {
		setInts(payload, values, map[string]string{"pid": "pid", "window_id": "window_id"})
		setStrings(payload, values, map[string]string{
			"app":           "app",
			"window":        "window",
			"delivery":      "delivery_mode",
			"scope":         "scope",
			"element_token": "element_token",
		})
		if b, _ := values["foreground"].(bool); b {
			payload["delivery_mode"] = "foreground"
		}
	}
	tagDesktop := func(values map[string]any, action string) {
		values["plugin_id"] = "desktop-control"
		values["capability_id"] = action
	}

	status := &commandDefinition{
		name: "status",
		help: "Inspect desktop control driver status, mode, and blocked shortcuts",
		capability: func(map[string]any, Config) (string, map[string]any, error) {
			return "ext.desktop-control.status", map[string]any{}, nil
		},
	}

	displays := &commandDefinition{
		name: "displays",
		help: "List connected monitors, bounds, resolution, DPI, and scale",
		capability: func(map[string]any, Config) (string, map[string]any, error) {
			return "ext.desktop-control.displays", map[string]any{}, nil
		},
	}

	windowsCmd := &commandDefinition{
		name: "windows",
		help: "List open top-level desktop windows with pid, window_id, title, and bounds",
		options: []optionDefinition{
			{name: "app", flags: []string{"--app", "-a"}, metavar: "NAME", kind: kindString, help: "Filter by app name substring"},
			{name: "pid", flags: []string{"--pid"}, metavar: "PID", kind: kindInteger, help: "Filter by process ID"},
			{name: "on_screen", flags: []string{"--on-screen"}, kind: kindBool, help: "Only include currently visible on-screen windows"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			setStrings(payload, values, map[string]string{"app": "app"})
			setInts(payload, values, map[string]string{"pid": "pid"})
			if b, _ := values["on_screen"].(bool); b {
				payload["on_screen_only"] = true
			}
			return "ext.desktop-control.windows", payload, nil
		},
	}

	snapshot := &commandDefinition{
		name: "snapshot",
		help: "Capture UI accessibility tree with element labels and optional screenshot",
		options: append([]optionDefinition{
			{name: "vision", flags: []string{"--vision"}, kind: kindBool, help: "Include screenshot image"},
			{name: "no_annotation", flags: []string{"--no-annotation"}, kind: kindBool, help: "Disable numbered element boxes on screenshot"},
			{name: "no_ui_tree", flags: []string{"--no-ui-tree"}, kind: kindBool, help: "Skip UI tree extraction"},
			{name: "dom", flags: []string{"--dom"}, kind: kindBool, help: "Extract browser DOM elements when focused on a browser"},
			{name: "display", flags: []string{"--display"}, metavar: "INDICES", kind: kindString, help: "Display indices (e.g. 0 or 0,1)"},
			{name: "region", flags: []string{"--region"}, metavar: "L,T,R,B", kind: kindString, help: "Capture rectangle [left,top,right,bottom] (overrides --display)"},
			{name: "query", flags: []string{"--query", "-q"}, metavar: "FILTER", kind: kindString, help: "Case-insensitive element filter (e.g. 'Save|OK')"},
			{name: "since", flags: []string{"--since"}, metavar: "SNAP_ID", kind: kindString, help: "Diff-only re-read against snapshot_id or 'latest'"},
			{name: "max_elements", flags: []string{"--max-elements"}, metavar: "N", kind: kindInteger, help: "Max accessibility elements to walk"},
			{name: "max_depth", flags: []string{"--max-depth"}, metavar: "N", kind: kindInteger, help: "Max accessibility tree depth"},
			{name: "max_dim", flags: []string{"--max-dim", "--max-image-dimension"}, metavar: "PX", kind: kindInteger, help: "Long-edge cap in pixels (0 = native resolution)"},
			{name: "scope", flags: []string{"--scope"}, metavar: "SCOPE", kind: kindString, help: "window | desktop"},
			{name: "output", flags: []string{"-o", "--output"}, metavar: "PATH", kind: kindString, help: "Save returned screenshot image to file path"},
		}, windowTargetOptions()...),
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			tagDesktop(values, "snapshot")
			payload := map[string]any{}
			if b, _ := values["vision"].(bool); b {
				payload["use_vision"] = true
			}
			if b, _ := values["no_annotation"].(bool); b {
				payload["use_annotation"] = false
			}
			if b, _ := values["no_ui_tree"].(bool); b {
				payload["use_ui_tree"] = false
			}
			if b, _ := values["dom"].(bool); b {
				payload["use_dom"] = true
			}
			setStrings(payload, values, map[string]string{
				"display": "display",
				"region":  "region",
				"query":   "query",
				"since":   "since",
				"scope":   "scope",
				"app":     "app",
				"window":  "window",
			})
			setInts(payload, values, map[string]string{
				"pid":          "pid",
				"window_id":    "window_id",
				"max_elements": "max_elements",
				"max_depth":    "max_depth",
				"max_dim":      "max_image_dimension",
			})
			return "ext.desktop-control.snapshot", payload, nil
		},
		handleResult: materializeExtensionImages,
	}

	screenshot := &commandDefinition{
		name: "screenshot",
		help: "Capture fast desktop or background window screenshot (saved automatically to a local file)",
		options: append([]optionDefinition{
			{name: "annotation", flags: []string{"--annotation"}, kind: kindBool, help: "Annotate UI elements"},
			{name: "display", flags: []string{"--display"}, metavar: "INDICES", kind: kindString, help: "Display indices (e.g. 0 or 0,1)"},
			{name: "region", flags: []string{"--region"}, metavar: "L,T,R,B", kind: kindString, help: "Capture rectangle [left,top,right,bottom] (overrides --display)"},
			{name: "max_dim", flags: []string{"--max-dim", "--max-image-dimension"}, metavar: "PX", kind: kindInteger, help: "Long-edge cap in pixels (0 = native 1:1 resolution)"},
			{name: "goal", flags: []string{"--goal", "--expected-goal"}, metavar: "TEXT", kind: kindString, help: "Expected goal hint for visual_guard"},
			{name: "skip_visual_guard", flags: []string{"--skip-visual-guard"}, kind: kindBool, help: "Skip multimodal screen guard check"},
			{name: "exclude_apps", flags: []string{"--exclude-apps"}, metavar: "APPS", kind: kindString, help: "Comma-separated sensitive apps to blackout on screenshot"},
			{name: "private_app", flags: []string{"--private-app"}, metavar: "APP", kind: kindString, help: "Private mask: keep only this app's window visible, blackout rest"},
			{name: "output", flags: []string{"-o", "--output"}, metavar: "PATH", kind: kindString, help: "Save screenshot image to file path"},
		}, windowTargetOptions()...),
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			tagDesktop(values, "screenshot")
			payload := map[string]any{}
			if b, _ := values["annotation"].(bool); b {
				payload["use_annotation"] = true
			}
			if b, _ := values["skip_visual_guard"].(bool); b {
				payload["skip_visual_guard"] = true
			}
			setStrings(payload, values, map[string]string{
				"display":      "display",
				"region":       "region",
				"goal":         "expected_goal",
				"app":          "app",
				"window":       "window",
				"exclude_apps": "exclude_apps",
				"private_app":  "private_app",
			})
			setInts(payload, values, map[string]string{
				"pid":       "pid",
				"window_id": "window_id",
				"max_dim":   "max_image_dimension",
			})
			return "ext.desktop-control.screenshot", payload, nil
		},
		handleResult: materializeExtensionImages,
	}

	visualCheck := &commandDefinition{
		name: "visual-check",
		help: "Run multimodal UI visual QA on a desktop capture or screenshot file(s)",
		options: []optionDefinition{
			{name: "image", flags: []string{"--image", "--image-path"}, metavar: "PATHS", kind: kindString, help: "Local screenshot path (comma-separated for up to 4 files)"},
			{name: "context", flags: []string{"--context"}, metavar: "TEXT", kind: kindString, help: "Description of the UI view being verified"},
			{name: "viewport", flags: []string{"--viewport", "--viewport-hint"}, metavar: "HINT", kind: kindString, help: "Viewport/theme hint (e.g. 'desktop 1440x900 light')"},
			{name: "display", flags: []string{"--display"}, metavar: "INDICES", kind: kindString, help: "Display indices when capturing live desktop"},
			{name: "annotation", flags: []string{"--annotation"}, kind: kindBool, help: "Annotate UI elements when capturing live desktop"},
			{name: "output", flags: []string{"-o", "--output"}, metavar: "PATH", kind: kindString, help: "Save captured screenshot image to file path"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			tagDesktop(values, "visual_check")
			payload := map[string]any{}
			if img, ok := values["image"].(string); ok && strings.TrimSpace(img) != "" {
				if strings.Contains(img, ",") {
					payload["image_paths"] = img
				} else {
					payload["image_path"] = strings.TrimSpace(img)
				}
			}
			if b, _ := values["annotation"].(bool); b {
				payload["use_annotation"] = true
			}
			setStrings(payload, values, map[string]string{
				"context":  "context",
				"viewport": "viewport_hint",
				"display":  "display",
			})
			return "ext.desktop-control.visual_check", payload, nil
		},
		handleResult: materializeExtensionImages,
	}

	appCmd := &commandDefinition{
		name: "app",
		help: "Launch, switch to, or resize a desktop application window",
		options: []optionDefinition{
			{name: "mode", flags: []string{"--mode", "-m"}, metavar: "MODE", kind: kindString, help: "launch | switch | resize | launch_executable (default launch)"},
			{name: "name", flags: []string{"--name", "-n"}, metavar: "NAME", kind: kindString, help: "Application or window title"},
			{name: "aumid", flags: []string{"--aumid"}, metavar: "AUMID", kind: kindString, help: "Packaged app AUMID (e.g. Microsoft.Paint_8wekyb3d8bbwe!App)"},
			{name: "pid", flags: []string{"--pid"}, metavar: "PID", kind: kindInteger, help: "Window process ID (for resize/switch)"},
			{name: "window_id", flags: []string{"--window-id"}, metavar: "HWND", kind: kindInteger, help: "Window handle HWND (for resize/switch)"},
			{name: "window_loc", flags: []string{"--window-loc"}, metavar: "X,Y", kind: kindString, help: "Top-left coordinates for resize"},
			{name: "window_size", flags: []string{"--window-size"}, metavar: "W,H", kind: kindString, help: "Target width,height for resize"},
			{name: "executable", flags: []string{"--executable"}, metavar: "PATH", kind: kindString, help: "Executable path for mode=launch_executable"},
			{name: "args", flags: []string{"--args"}, metavar: "JSON", kind: kindString, help: "Arguments array JSON for mode=launch_executable"},
			{name: "cwd", flags: []string{"--cwd"}, metavar: "DIR", kind: kindString, help: "Working directory for mode=launch_executable"},
			{name: "start_minimized", flags: []string{"--start-minimized"}, kind: kindBool, help: "Launch window minimized (cua-driver)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			setInts(payload, values, map[string]string{"pid": "pid", "window_id": "window_id"})
			setStrings(payload, values, map[string]string{
				"mode":        "mode",
				"name":        "name",
				"aumid":       "aumid",
				"window_loc":  "window_loc",
				"window_size": "window_size",
				"executable":  "executable",
				"args":        "args",
				"cwd":         "cwd",
			})
			if b, _ := values["start_minimized"].(bool); b {
				payload["start_minimized"] = true
			}
			return "ext.desktop-control.app", payload, nil
		},
	}

	click := &commandDefinition{
		name: "click",
		help: "Click or hover a UI element by snapshot label, element_token, semantic target, or coordinates",
		options: append(append([]optionDefinition{
			{name: "label", flags: []string{"--label", "-l"}, metavar: "N", kind: kindInteger, help: "UI element label from snapshot"},
			{name: "element_token", flags: []string{"--element-token"}, metavar: "TOKEN", kind: kindString, help: "Explicit cua-driver element_token (<snapshot_id>:N)"},
			{name: "target", flags: []string{"--target"}, metavar: "DESC", kind: kindString, help: "Semantic UI element description (e.g. '搜索框', 'Save button')"},
			{name: "loc", flags: []string{"--loc"}, metavar: "X,Y", kind: kindString, help: "Coordinates x,y (window-local when --pid/--window-id/--app set, else desktop)"},
			{name: "button", flags: []string{"--button"}, metavar: "BTN", kind: kindString, help: "left | right | middle (default left)"},
			{name: "clicks", flags: []string{"--clicks"}, metavar: "N", kind: kindInteger, help: "0=hover, 1=single, 2=double (default 1)"},
			{name: "confirmed", flags: []string{"--confirmed"}, kind: kindBool, help: "Explicit user confirmation for high-risk UI controls (Send/Delete/Pay)"},
		}, windowTargetOptions()...), deliveryOptions()...),
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			setInts(payload, values, map[string]string{"label": "label", "clicks": "clicks"})
			setStrings(payload, values, map[string]string{"loc": "loc", "button": "button", "target": "target"})
			applyWindowAndDelivery(payload, values)
			if b, _ := values["confirmed"].(bool); b {
				payload["confirmed"] = true
			}
			if payload["label"] == nil && payload["loc"] == nil && payload["element_token"] == nil && payload["target"] == nil {
				return "", nil, errors.New("click requires --label, --element-token, --target, or --loc")
			}
			return "ext.desktop-control.click", payload, nil
		},
	}

	typeCmd := &commandDefinition{
		name: "type",
		help: "Type text into a UI element by label, element_token, semantic target, or coordinates",
		options: append(append([]optionDefinition{
			{name: "text", flags: []string{"--text", "-t"}, metavar: "TEXT", kind: kindString, required: true, help: "Text to type"},
			{name: "label", flags: []string{"--label", "-l"}, metavar: "N", kind: kindInteger, help: "UI element label from snapshot"},
			{name: "element_token", flags: []string{"--element-token"}, metavar: "TOKEN", kind: kindString, help: "Explicit cua-driver element_token (<snapshot_id>:N)"},
			{name: "target", flags: []string{"--target"}, metavar: "DESC", kind: kindString, help: "Semantic UI element description (e.g. '搜索框')"},
			{name: "loc", flags: []string{"--loc"}, metavar: "X,Y", kind: kindString, help: "Coordinates x,y"},
			{name: "clear", flags: []string{"--clear"}, kind: kindBool, help: "Clear existing field content first"},
			{name: "caret", flags: []string{"--caret"}, metavar: "POS", kind: kindString, help: "start | idle | end"},
			{name: "enter", flags: []string{"--enter", "--press-enter"}, kind: kindBool, help: "Press Enter after typing"},
			{name: "confirmed", flags: []string{"--confirmed"}, kind: kindBool, help: "Explicit user confirmation for messaging Enter/newline or password fields"},
		}, windowTargetOptions()...), deliveryOptions()...),
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"text": values["text"]}
			setInts(payload, values, map[string]string{"label": "label"})
			setStrings(payload, values, map[string]string{"loc": "loc", "caret": "caret_position", "target": "target"})
			applyWindowAndDelivery(payload, values)
			if b, _ := values["clear"].(bool); b {
				payload["clear"] = true
			}
			if b, _ := values["enter"].(bool); b {
				payload["press_enter"] = true
			}
			if b, _ := values["confirmed"].(bool); b {
				payload["confirmed"] = true
			}
			if payload["label"] == nil && payload["loc"] == nil && payload["element_token"] == nil && payload["target"] == nil && payload["pid"] == nil && payload["app"] == nil {
				return "", nil, errors.New("type requires --label, --element-token, --target, --loc, or --pid/--app")
			}
			return "ext.desktop-control.type", payload, nil
		},
	}

	scroll := &commandDefinition{
		name: "scroll",
		help: "Scroll vertically or horizontally at a UI element or coordinates",
		options: append(append([]optionDefinition{
			{name: "label", flags: []string{"--label", "-l"}, metavar: "N", kind: kindInteger, help: "UI element label from snapshot"},
			{name: "element_token", flags: []string{"--element-token"}, metavar: "TOKEN", kind: kindString, help: "Explicit cua-driver element_token"},
			{name: "loc", flags: []string{"--loc"}, metavar: "X,Y", kind: kindString, help: "Coordinates x,y"},
			{name: "axis", flags: []string{"--axis", "--type"}, metavar: "AXIS", kind: kindString, help: "vertical | horizontal"},
			{name: "direction", flags: []string{"--direction", "-d"}, metavar: "DIR", kind: kindString, help: "up | down | left | right"},
			{name: "wheels", flags: []string{"--wheels", "--wheel-times"}, metavar: "N", kind: kindInteger, help: "Number of scroll wheel ticks"},
		}, windowTargetOptions()...), deliveryOptions()...),
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			setInts(payload, values, map[string]string{"label": "label", "wheels": "wheel_times"})
			setStrings(payload, values, map[string]string{"loc": "loc", "axis": "type", "direction": "direction"})
			applyWindowAndDelivery(payload, values)
			return "ext.desktop-control.scroll", payload, nil
		},
	}

	move := &commandDefinition{
		name: "move",
		help: "Move mouse cursor or drag-and-drop",
		options: append(append([]optionDefinition{
			{name: "label", flags: []string{"--label", "-l"}, metavar: "N", kind: kindInteger, help: "Target UI element label"},
			{name: "loc", flags: []string{"--loc"}, metavar: "X,Y", kind: kindString, help: "Target coordinates x,y"},
			{name: "drag", flags: []string{"--drag"}, kind: kindBool, help: "Hold mouse button while moving"},
			{name: "from_loc", flags: []string{"--from-loc"}, metavar: "X,Y", kind: kindString, help: "Start coordinates x,y when dragging"},
			{name: "button", flags: []string{"--button"}, metavar: "BTN", kind: kindString, help: "Mouse button when dragging: left | right | middle"},
			{name: "steps", flags: []string{"--steps"}, metavar: "N", kind: kindInteger, help: "Intermediate pointer events along drag path (1..200)"},
			{name: "duration", flags: []string{"--duration"}, metavar: "SEC", kind: kindString, help: "Movement duration in seconds"},
			{name: "duration_ms", flags: []string{"--duration-ms"}, metavar: "MS", kind: kindInteger, help: "Drag duration in milliseconds (0..10000)"},
		}, windowTargetOptions()...), deliveryOptions()...),
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			setInts(payload, values, map[string]string{"label": "label", "steps": "steps", "duration_ms": "duration_ms"})
			setStrings(payload, values, map[string]string{"loc": "loc", "from_loc": "from_loc", "duration": "duration", "button": "button"})
			applyWindowAndDelivery(payload, values)
			if b, _ := values["drag"].(bool); b {
				payload["drag"] = true
			}
			if payload["label"] == nil && payload["loc"] == nil {
				return "", nil, errors.New("move requires --label or --loc")
			}
			return "ext.desktop-control.move", payload, nil
		},
	}

	shortcut := &commandDefinition{
		name: "shortcut",
		help: "Send a keyboard shortcut (e.g. ctrl+s, alt+tab)",
		options: append(append([]optionDefinition{
			{name: "keys", flags: []string{"--keys", "--shortcut", "-k"}, metavar: "COMBO", kind: kindString, required: true, help: "Shortcut combination (e.g. ctrl+s)"},
			{name: "element_token", flags: []string{"--element-token"}, metavar: "TOKEN", kind: kindString, help: "Explicit cua-driver element_token"},
		}, windowTargetOptions()...), deliveryOptions()...),
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"shortcut": values["keys"]}
			applyWindowAndDelivery(payload, values)
			return "ext.desktop-control.shortcut", payload, nil
		},
	}

	wait := &commandDefinition{
		name: "wait",
		help: "Pause fixed seconds (decimals allowed) or wait for a UI condition",
		options: []optionDefinition{
			{name: "duration", flags: []string{"--duration", "-d"}, metavar: "SEC", kind: kindString, help: "Wait duration in seconds (e.g. 0.5)"},
			{name: "condition", flags: []string{"--condition"}, metavar: "COND", kind: kindString, help: "text_exists | active_window | element_exists | element_enabled | focused_element"},
			{name: "text", flags: []string{"--text"}, metavar: "TEXT", kind: kindString, help: "Text or element name to match"},
			{name: "window", flags: []string{"--window", "--window-name"}, metavar: "NAME", kind: kindString, help: "Window title for active_window condition"},
			{name: "timeout", flags: []string{"--timeout"}, metavar: "SEC", kind: kindString, help: "Condition timeout seconds (default 10)"},
			{name: "interval", flags: []string{"--interval"}, metavar: "SEC", kind: kindString, help: "Poll interval seconds (default 0.25)"},
			{name: "dom", flags: []string{"--dom"}, kind: kindBool, help: "Search browser DOM for condition"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			setStrings(payload, values, map[string]string{
				"duration":  "duration",
				"condition": "condition",
				"text":      "text",
				"window":    "window_name",
				"timeout":   "timeout",
				"interval":  "interval",
			})
			if b, _ := values["dom"].(bool); b {
				payload["use_dom"] = true
			}
			if payload["duration"] == nil && payload["condition"] == nil {
				return "", nil, errors.New("wait requires --duration or --condition")
			}
			return "ext.desktop-control.wait", payload, nil
		},
	}

	clipboard := &commandDefinition{
		name: "clipboard",
		help: "Read or write host system clipboard text",
		options: []optionDefinition{
			{name: "mode", flags: []string{"--mode", "-m"}, metavar: "MODE", kind: kindString, help: "get | set (default get)"},
			{name: "text", flags: []string{"--text", "-t"}, metavar: "TEXT", kind: kindString, help: "Text to write when --mode set"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			setStrings(payload, values, map[string]string{"mode": "mode", "text": "text"})
			return "ext.desktop-control.clipboard", payload, nil
		},
	}

	multiSelect := &commandDefinition{
		name: "multi-select",
		help: "Select multiple UI items in one call by snapshot labels or coordinates",
		options: []optionDefinition{
			{name: "labels", flags: []string{"--labels"}, metavar: "IDS", kind: kindString, help: "Comma-separated or JSON integer labels (e.g. 3,5,7)"},
			{name: "locs", flags: []string{"--locs"}, metavar: "JSON", kind: kindString, help: "JSON array of [x,y] pairs"},
			{name: "no_ctrl", flags: []string{"--no-ctrl"}, kind: kindBool, help: "Click sequentially without holding Ctrl"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			setStrings(payload, values, map[string]string{"labels": "labels", "locs": "locs"})
			if payload["labels"] == nil && payload["locs"] == nil {
				return "", nil, errors.New("multi-select requires --labels or --locs")
			}
			if b, _ := values["no_ctrl"].(bool); b {
				payload["press_ctrl"] = false
			}
			return "ext.desktop-control.multi_select", payload, nil
		},
	}

	multiEdit := &commandDefinition{
		name: "multi-edit",
		help: "Fill multiple input fields in one call via [[label,text],...] or [[x,y,text],...]",
		options: []optionDefinition{
			{name: "labels", flags: []string{"--labels"}, metavar: "JSON", kind: kindString, help: "JSON array of [label, text] pairs"},
			{name: "locs", flags: []string{"--locs"}, metavar: "JSON", kind: kindString, help: "JSON array of [x, y, text] triples"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			setStrings(payload, values, map[string]string{"labels": "labels", "locs": "locs"})
			if payload["labels"] == nil && payload["locs"] == nil {
				return "", nil, errors.New("multi-edit requires --labels or --locs")
			}
			return "ext.desktop-control.multi_edit", payload, nil
		},
	}

	stepsCmd := &commandDefinition{
		name: "steps",
		help: "Execute a bounded batch (1..64) of GUI steps in one round-trip (cua-driver run_steps)",
		options: append(append([]optionDefinition{
			{name: "steps", flags: []string{"--steps"}, metavar: "JSON", kind: kindString, help: "JSON array of 1..64 steps: [{tool, args}, ...]"},
			{name: "steps_file", flags: []string{"--steps-file", "-f"}, metavar: "PATH", kind: kindString, help: "Read steps JSON array from file"},
			{name: "delay_ms", flags: []string{"--delay-ms"}, metavar: "MS", kind: kindInteger, help: "Delay between steps in milliseconds (0..2000)"},
			{name: "foreground_fallback", flags: []string{"--foreground-fallback"}, kind: kindBool, help: "Retry steps rejected by background input once in foreground"},
			{name: "observe", flags: []string{"--observe"}, kind: kindBool, help: "Read post-batch window state diff"},
			{name: "observe_screenshot", flags: []string{"--observe-screenshot"}, kind: kindBool, help: "Read post-batch window state with screenshot"},
			{name: "output", flags: []string{"-o", "--output"}, metavar: "PATH", kind: kindString, help: "Save observed screenshot image to file path"},
		}, windowTargetOptions()...), deliveryOptions()...),
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			tagDesktop(values, "steps")
			rawSteps, _ := values["steps"].(string)
			if fpath, ok := values["steps_file"].(string); ok && strings.TrimSpace(fpath) != "" {
				data, err := os.ReadFile(strings.TrimSpace(fpath))
				if err != nil {
					return "", nil, err
				}
				rawSteps = string(data)
			}
			if strings.TrimSpace(rawSteps) == "" {
				return "", nil, errors.New("steps requires --steps JSON or --steps-file PATH")
			}
			payload := map[string]any{"steps": rawSteps}
			setInts(payload, values, map[string]string{"delay_ms": "delay_ms"})
			applyWindowAndDelivery(payload, values)
			if b, _ := values["foreground_fallback"].(bool); b {
				payload["foreground_fallback"] = true
			}
			if b, _ := values["observe_screenshot"].(bool); b {
				payload["observe"] = map[string]any{"include_screenshot": true}
			} else if b, _ := values["observe"].(bool); b {
				payload["observe"] = map[string]any{}
			}
			return "ext.desktop-control.steps", payload, nil
		},
		handleResult: materializeExtensionImages,
	}

	avatarDisplay := &commandDefinition{
		name: "avatar-display",
		help: "Switch Astrorder desktop holographic avatar mode (fullscreen | mini | hidden | status)",
		options: []optionDefinition{
			{name: "mode", flags: []string{"--mode", "-m"}, metavar: "MODE", kind: kindString, required: true, help: "fullscreen | mini | hidden | status"},
			{name: "corner", flags: []string{"--corner"}, metavar: "CORNER", kind: kindString, help: "bottom_right | bottom_left | top_right | top_left"},
			{name: "reason", flags: []string{"--reason"}, metavar: "TEXT", kind: kindString, help: "Brief reason for mode switch"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"mode": values["mode"]}
			setStrings(payload, values, map[string]string{"corner": "corner", "reason": "reason"})
			return "ext.desktop-control.avatar_display", payload, nil
		},
	}

	guideCmd := &commandDefinition{
		name: "guide",
		help: "Draw visual-only screen guidance overlay (box, circle, arrow, step, card, clear) without clicking",
		options: append([]optionDefinition{
			{name: "marks", flags: []string{"--marks"}, metavar: "JSON", kind: kindString, help: "JSON array of guide marks"},
			{name: "kind", flags: []string{"--kind", "-k"}, metavar: "KIND", kind: kindString, help: "box | circle | arrow | step | label | card | clear"},
			{name: "target", flags: []string{"--target"}, metavar: "DESC", kind: kindString, help: "Semantic UI element description to point at"},
			{name: "element_label", flags: []string{"--label", "-l"}, metavar: "N", kind: kindInteger, help: "UIA [N] element label from snapshot"},
			{name: "caption", flags: []string{"--caption"}, metavar: "TEXT", kind: kindString, help: "Short label text beside the highlight"},
			{name: "title", flags: []string{"--title"}, metavar: "TEXT", kind: kindString, help: "Card title when kind=card"},
			{name: "text", flags: []string{"--text"}, metavar: "TEXT", kind: kindString, help: "Card body text when kind=card"},
			{name: "color", flags: []string{"--color"}, metavar: "HEX", kind: kindString, help: "Hex accent color (e.g. #38bdf8 or #f59e0b)"},
			{name: "x", flags: []string{"--x"}, metavar: "PX", kind: kindInteger, help: "Screen X coordinate"},
			{name: "y", flags: []string{"--y"}, metavar: "PX", kind: kindInteger, help: "Screen Y coordinate"},
			{name: "w", flags: []string{"--w"}, metavar: "PX", kind: kindInteger, help: "Box width"},
			{name: "h", flags: []string{"--h"}, metavar: "PX", kind: kindInteger, help: "Box height"},
			{name: "r", flags: []string{"--r"}, metavar: "PX", kind: kindInteger, help: "Circle radius"},
			{name: "x2", flags: []string{"--x2"}, metavar: "PX", kind: kindInteger, help: "Arrow end X"},
			{name: "y2", flags: []string{"--y2"}, metavar: "PX", kind: kindInteger, help: "Arrow end Y"},
			{name: "step_num", flags: []string{"--step"}, metavar: "N", kind: kindInteger, help: "Numbered step badge"},
			{name: "ttl_ms", flags: []string{"--ttl-ms"}, metavar: "MS", kind: kindInteger, help: "Auto-fade duration in ms (1500..30000)"},
			{name: "clear", flags: []string{"--clear"}, kind: kindBool, help: "Clear all active screen annotations"},
		}, windowTargetOptions()...),
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			setStrings(payload, values, map[string]string{
				"marks": "marks", "kind": "kind", "target": "target",
				"caption": "label", "title": "title", "text": "text", "color": "color",
				"app": "app", "window": "window",
			})
			setInts(payload, values, map[string]string{
				"element_label": "element_label", "x": "x", "y": "y", "w": "w", "h": "h",
				"r": "r", "x2": "x2", "y2": "y2", "step_num": "step_num", "ttl_ms": "ttl_ms",
				"pid": "pid", "window_id": "window_id",
			})
			if b, _ := values["clear"].(bool); b {
				payload["clear"] = true
			}
			return "ext.desktop-control.guide", payload, nil
		},
	}

	findTargetCmd := &commandDefinition{
		name: "find-target",
		help: "Locate a UI element by natural-language description (UIA tree first, vision grounding fallback)",
		options: append([]optionDefinition{
			{name: "target", flags: []string{"--target", "-q"}, metavar: "DESC", kind: kindString, required: true, help: "Element description (e.g. '搜索框', '第二个结果', 'Save button')"},
			{name: "uia_only", flags: []string{"--uia-only"}, kind: kindBool, help: "Only use local UIA tree without vision fallback"},
			{name: "refresh", flags: []string{"--refresh"}, kind: kindBool, help: "Capture fresh UIA snapshot before matching"},
		}, windowTargetOptions()...),
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"target": values["target"]}
			setStrings(payload, values, map[string]string{"app": "app", "window": "window"})
			setInts(payload, values, map[string]string{"pid": "pid", "window_id": "window_id"})
			if b, _ := values["uia_only"].(bool); b {
				payload["uia_only"] = true
			}
			if b, _ := values["refresh"].(bool); b {
				payload["refresh"] = true
			}
			return "ext.desktop-control.find_target", payload, nil
		},
	}

	return &commandDefinition{
		name: "desktop",
		help: "Control host desktop GUI (wraps desktop-control plugin)",
		children: []*commandDefinition{
			status,
			displays,
			windowsCmd,
			snapshot,
			screenshot,
			visualCheck,
			appCmd,
			click,
			typeCmd,
			scroll,
			move,
			shortcut,
			wait,
			clipboard,
			multiSelect,
			multiEdit,
			stepsCmd,
			avatarDisplay,
			guideCmd,
			findTargetCmd,
		},
	}
}
