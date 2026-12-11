package agentcli

import (
	"errors"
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

	snapshot := &commandDefinition{
		name: "snapshot",
		help: "Capture UI accessibility tree with element labels and optional screenshot",
		options: []optionDefinition{
			{name: "vision", flags: []string{"--vision"}, kind: kindBool, help: "Include screenshot image"},
			{name: "no_annotation", flags: []string{"--no-annotation"}, kind: kindBool, help: "Disable numbered element boxes on screenshot"},
			{name: "no_ui_tree", flags: []string{"--no-ui-tree"}, kind: kindBool, help: "Skip UI tree extraction"},
			{name: "dom", flags: []string{"--dom"}, kind: kindBool, help: "Extract browser DOM elements when focused on a browser"},
			{name: "display", flags: []string{"--display"}, metavar: "INDICES", kind: kindString, help: "Display indices (e.g. 0 or 0,1)"},
			{name: "region", flags: []string{"--region"}, metavar: "L,T,R,B", kind: kindString, help: "Capture rectangle [left,top,right,bottom] (overrides --display)"},
			{name: "output", flags: []string{"-o", "--output"}, metavar: "PATH", kind: kindString, help: "Save returned screenshot image to file path"},
		},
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
			setStrings(payload, values, map[string]string{"display": "display", "region": "region"})
			return "ext.desktop-control.snapshot", payload, nil
		},
		handleResult: materializeExtensionImages,
	}

	screenshot := &commandDefinition{
		name: "screenshot",
		help: "Capture fast desktop screenshot (saved automatically to a local file)",
		options: []optionDefinition{
			{name: "annotation", flags: []string{"--annotation"}, kind: kindBool, help: "Annotate UI elements"},
			{name: "display", flags: []string{"--display"}, metavar: "INDICES", kind: kindString, help: "Display indices (e.g. 0 or 0,1)"},
			{name: "region", flags: []string{"--region"}, metavar: "L,T,R,B", kind: kindString, help: "Capture rectangle [left,top,right,bottom] (overrides --display)"},
			{name: "goal", flags: []string{"--goal", "--expected-goal"}, metavar: "TEXT", kind: kindString, help: "Expected goal hint for visual_guard"},
			{name: "skip_visual_guard", flags: []string{"--skip-visual-guard"}, kind: kindBool, help: "Skip multimodal screen guard check"},
			{name: "output", flags: []string{"-o", "--output"}, metavar: "PATH", kind: kindString, help: "Save screenshot image to file path"},
		},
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
				"display": "display",
				"region":  "region",
				"goal":    "expected_goal",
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
			{name: "window_loc", flags: []string{"--window-loc"}, metavar: "X,Y", kind: kindString, help: "Top-left coordinates for resize"},
			{name: "window_size", flags: []string{"--window-size"}, metavar: "W,H", kind: kindString, help: "Target width,height for resize"},
			{name: "executable", flags: []string{"--executable"}, metavar: "PATH", kind: kindString, help: "Executable path for mode=launch_executable"},
			{name: "args", flags: []string{"--args"}, metavar: "JSON", kind: kindString, help: "Arguments array JSON for mode=launch_executable"},
			{name: "cwd", flags: []string{"--cwd"}, metavar: "DIR", kind: kindString, help: "Working directory for mode=launch_executable"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			setStrings(payload, values, map[string]string{
				"mode":        "mode",
				"name":        "name",
				"window_loc":  "window_loc",
				"window_size": "window_size",
				"executable":  "executable",
				"args":        "args",
				"cwd":         "cwd",
			})
			return "ext.desktop-control.app", payload, nil
		},
	}

	click := &commandDefinition{
		name: "click",
		help: "Click or hover a UI element by snapshot label or screen coordinates",
		options: []optionDefinition{
			{name: "label", flags: []string{"--label", "-l"}, metavar: "N", kind: kindInteger, help: "UI element label from snapshot"},
			{name: "loc", flags: []string{"--loc"}, metavar: "X,Y", kind: kindString, help: "Screen coordinates x,y"},
			{name: "button", flags: []string{"--button"}, metavar: "BTN", kind: kindString, help: "left | right | middle (default left)"},
			{name: "clicks", flags: []string{"--clicks"}, metavar: "N", kind: kindInteger, help: "0=hover, 1=single, 2=double (default 1)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			setInts(payload, values, map[string]string{"label": "label", "clicks": "clicks"})
			setStrings(payload, values, map[string]string{"loc": "loc", "button": "button"})
			if payload["label"] == nil && payload["loc"] == nil {
				return "", nil, errors.New("click requires --label or --loc")
			}
			return "ext.desktop-control.click", payload, nil
		},
	}

	typeCmd := &commandDefinition{
		name: "type",
		help: "Type text into a UI element by label or coordinates",
		options: []optionDefinition{
			{name: "text", flags: []string{"--text", "-t"}, metavar: "TEXT", kind: kindString, required: true, help: "Text to type"},
			{name: "label", flags: []string{"--label", "-l"}, metavar: "N", kind: kindInteger, help: "UI element label from snapshot"},
			{name: "loc", flags: []string{"--loc"}, metavar: "X,Y", kind: kindString, help: "Screen coordinates x,y"},
			{name: "clear", flags: []string{"--clear"}, kind: kindBool, help: "Clear existing field content first"},
			{name: "caret", flags: []string{"--caret"}, metavar: "POS", kind: kindString, help: "start | idle | end"},
			{name: "enter", flags: []string{"--enter", "--press-enter"}, kind: kindBool, help: "Press Enter after typing"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"text": values["text"]}
			setInts(payload, values, map[string]string{"label": "label"})
			setStrings(payload, values, map[string]string{"loc": "loc", "caret": "caret_position"})
			if b, _ := values["clear"].(bool); b {
				payload["clear"] = true
			}
			if b, _ := values["enter"].(bool); b {
				payload["press_enter"] = true
			}
			if payload["label"] == nil && payload["loc"] == nil {
				return "", nil, errors.New("type requires --label or --loc")
			}
			return "ext.desktop-control.type", payload, nil
		},
	}

	scroll := &commandDefinition{
		name: "scroll",
		help: "Scroll vertically or horizontally at a UI element or coordinates",
		options: []optionDefinition{
			{name: "label", flags: []string{"--label", "-l"}, metavar: "N", kind: kindInteger, help: "UI element label from snapshot"},
			{name: "loc", flags: []string{"--loc"}, metavar: "X,Y", kind: kindString, help: "Screen coordinates x,y"},
			{name: "axis", flags: []string{"--axis", "--type"}, metavar: "AXIS", kind: kindString, help: "vertical | horizontal"},
			{name: "direction", flags: []string{"--direction", "-d"}, metavar: "DIR", kind: kindString, help: "up | down | left | right"},
			{name: "wheels", flags: []string{"--wheels", "--wheel-times"}, metavar: "N", kind: kindInteger, help: "Number of scroll wheel ticks"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			setInts(payload, values, map[string]string{"label": "label", "wheels": "wheel_times"})
			setStrings(payload, values, map[string]string{"loc": "loc", "axis": "type", "direction": "direction"})
			return "ext.desktop-control.scroll", payload, nil
		},
	}

	move := &commandDefinition{
		name: "move",
		help: "Move mouse cursor or drag-and-drop",
		options: []optionDefinition{
			{name: "label", flags: []string{"--label", "-l"}, metavar: "N", kind: kindInteger, help: "Target UI element label"},
			{name: "loc", flags: []string{"--loc"}, metavar: "X,Y", kind: kindString, help: "Target coordinates x,y"},
			{name: "drag", flags: []string{"--drag"}, kind: kindBool, help: "Hold left mouse button while moving"},
			{name: "from_loc", flags: []string{"--from-loc"}, metavar: "X,Y", kind: kindString, help: "Start coordinates x,y when dragging"},
			{name: "duration", flags: []string{"--duration"}, metavar: "SEC", kind: kindString, help: "Movement duration in seconds"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			setInts(payload, values, map[string]string{"label": "label"})
			setStrings(payload, values, map[string]string{"loc": "loc", "from_loc": "from_loc", "duration": "duration"})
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
		options: []optionDefinition{
			{name: "keys", flags: []string{"--keys", "--shortcut", "-k"}, metavar: "COMBO", kind: kindString, required: true, help: "Shortcut combination (e.g. ctrl+s)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			return "ext.desktop-control.shortcut", map[string]any{"shortcut": values["keys"]}, nil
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

	return &commandDefinition{
		name: "desktop",
		help: "Control host desktop GUI (wraps desktop-control plugin)",
		children: []*commandDefinition{
			status,
			displays,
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
			avatarDisplay,
		},
	}
}
