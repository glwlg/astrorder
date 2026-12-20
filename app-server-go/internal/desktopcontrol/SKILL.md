---
name: astrorder-desktop-control
description: Use when inspecting or automating native desktop applications and OS GUI on the host computer via Astrorder (screenshots, window listing, UI accessibility tree snapshots, background-first clicks/drags/typing, batch steps, keyboard shortcuts, clipboard). Prefer CLI/APIs or astrorder-browser for web pages before falling back to desktop GUI control.
---

# Astrorder Desktop Control Plugin

Inspect and operate native desktop applications on the Astrorder host machine through a cross-platform GUI automation driver (**Cua Driver (`trycua/cua`)** by default when installed — supporting background-first non-disruptive control across Windows / macOS / Linux — with automatic **Windows-MCP** fallback on Windows). Works transparently even when your agent runs inside WSL or over SSH.

## When to Use (Capability Priority Ladder)

1. **CLI / File / API first**: Always prefer shell commands, file editing, or domain plugins when available.
2. **Browser pages -> `astrorder-browser`**: For web applications, prefer `astrorder-browser` over OS-level clicking.
3. **Native desktop apps -> `astrorder-desktop-control`**: Use this skill for native desktop software (Paint, Office, ERP, IM, IDE, dialogs), visual verification, or cross-app GUI workflows.
4. **Background-first & Steady-Foreground (Zero-Flicker)**: Start with `windows` to locate `pid` and `window_id`, then pass `--pid`/`--window-id` (or `--app`) to `snapshot`, `screenshot`, `click`, `type`, `move --drag`, and `steps`. UIA controls stay in **background** mode by default (zero focus steal). Whenever a canvas/Electron/WeChat workflow needs foreground input, call `app --mode switch` or pass `--delivery foreground` — Astrorder's `auto_hold` policy calls `bring_to_front` **once** to keep the window steady instead of flickering in and out on every step.
5. **UIA Snapshot + Label first, Coordinates second**: Start with `snapshot` to read the accessibility tree and `[N]` labels. Prefer `--label N` (automatically mapped to `element_token` on Cua Driver) over raw pixel coordinates whenever an element exists in the tree.

## Executable Location & Caller Identity

Use this installed skill's verified sibling executable: `<skill_dir>/scripts/aoa.exe` on Windows or `<skill_dir>/scripts/aoa` on Unix. Resolve `<skill_dir>` from the Agent's skill loader, never from cwd or an assumed PATH. In commands below, `aoa` means that exact executable.

Caller identity binding (`agent_id`, `connection_id`, `profile_name`, `runtime`) is resolved by the runtime:
- **Antigravity**: Uses `ANTIGRAVITY_CONVERSATION_ID` and resolves caller binding via `ASTRORDER_CALLER_CONFIG`.
  - Bash: `export ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH}}"`
  - PowerShell: `$env:ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH_WIN}}"`
- **Hermes**: Automatically discovers `<home>/astrorder-caller.json` and uses `HERMES_SESSION_ID`.
- **Codex**: Uses `CODEX_THREAD_ID` and resolves caller binding via `ASTRORDER_CALLER_CONFIG`.
  - Bash: `export ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH}}"`
  - PowerShell: `$env:ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH_WIN}}"`
- **Grok**: Uses runtime-provided `GROK_SESSION_ID` and caller binding via `ASTRORDER_CALLER_CONFIG`.
  - Bash: `export ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH}}"`
  - PowerShell: `$env:ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH_WIN}}"`

## Observation Commands (Safe in Read-Only Mode)

```bash
# Check platform, active backend (cua-driver / windows-mcp), version, mode, and blocked shortcuts
aoa desktop status

# List monitors, bounds, resolution, DPI, and scale
aoa desktop displays

# List open top-level windows with pid, window_id (HWND), app_name, title, and bounds
aoa desktop windows --on-screen
aoa desktop windows --app "Paint"

# Capture window or desktop accessibility UI tree + interactive element labels
aoa desktop snapshot --app "Paint" --vision --max-dim 0
aoa desktop snapshot --pid 1234 --window-id 56789 --query "Save|OK"
aoa desktop snapshot --pid 1234 --window-id 56789 --since latest

# Capture fast desktop or background window screenshot (saved automatically to a local file path)
aoa desktop screenshot --pid 1234 --window-id 56789 --max-dim 0 -o /tmp/window.png
aoa desktop screenshot --region 100,100,900,700 -o /tmp/desktop.png

# Run multimodal UI visual QA self-check on a screenshot file or fresh desktop capture
aoa desktop visual-check --context "Settings modal layout check"
aoa desktop visual-check --image /tmp/desktop.png --viewport "desktop 1440x900 light"
```

**Viewing Screenshots & Visual Guard**: Whenever `screenshot`, `snapshot --vision`, or `steps --observe-screenshot` returns images, `aoa` automatically writes each image to disk and replaces base64 data with `images[i].saved_path`. When a multimodal decision model is configured, Astrorder also attaches `visual_guard` (`blocker`, `page_state`, `requires_human_handoff`, `summary`) so you immediately detect CAPTCHAs, login walls, UAC dialogs, or crash screens before clicking blindly.

## Interaction Commands (Requires `interactive` Mode)

```bash
# Launch (non-activating on cua-driver), bind/switch, or resize a window
aoa desktop app --mode launch --name "Paint"
aoa desktop app --mode switch --name "Notepad"
aoa desktop app --mode resize --pid 1234 --window-id 56789 --window-loc 100,100 --window-size 1200,800

# Click by UI element label (preferred) or coordinates [x,y]
aoa desktop click --label 12
aoa desktop click --pid 1234 --window-id 56789 --loc 320,240 --button left --clicks 1
aoa desktop click --pid 1234 --window-id 56789 --loc 320,240 --delivery foreground

# Type text into an element or window coordinate
aoa desktop type --label 15 --text "hello world" --clear --enter

# Batch-execute up to 64 GUI steps in ONE round-trip (click, drag, type_text, set_value, hotkey, ...)
aoa desktop steps --pid 1234 --window-id 56789 --steps-file /tmp/strokes.json --foreground-fallback --observe-screenshot

# Batch-fill multiple inputs or multi-select multiple items
aoa desktop multi-edit --labels '[[12,"Alice"],[14,"alice@example.com"]]'
aoa desktop multi-select --labels 3,5,7

# Scroll vertically or horizontally
aoa desktop scroll --pid 1234 --window-id 56789 --direction down --wheels 3

# Hover or smooth drag (window-local screenshot pixels when --pid/--window-id set)
aoa desktop move --pid 1234 --window-id 56789 --drag --from-loc 200,200 --loc 600,400 --steps 25 --duration-ms 300

# Send keyboard shortcut (dangerous combos blocked by Astrorder policy)
aoa desktop shortcut --pid 1234 --window-id 56789 --keys ctrl+s

# Wait fixed seconds or poll for a UI condition
aoa desktop wait --duration 0.5
aoa desktop wait --condition active_window --window "Paint" --timeout 10

# Read or write clipboard
aoa desktop clipboard --mode get
aoa desktop clipboard --mode set --text "copied text"

# Control Astrorder Desktop Holographic Avatar display mode (safe even in read_only mode!)
aoa desktop avatar-display --mode mini --corner bottom_right --reason "后台播放音乐，保持角落轻陪伴"
aoa desktop avatar-display --mode hidden --reason "打开视频网站观看视频，完全隐藏画面并保持语音待命"
aoa desktop avatar-display --mode fullscreen --reason "回到全屏语音交流"
aoa desktop avatar-display --mode status

# Visual-only Guide overlay (boxes, arrows, step badges, answer cards — NEVER clicks, safe in read_only mode!)
aoa desktop guide --kind box --target "搜索框" --caption "在这里输入关键词" --ttl-ms 8000
aoa desktop guide --kind card --title "操作指引" --text "点击右上角设置图标进入偏好页"
aoa desktop guide --clear

# Semantic two-tier UI target locator (local UIA tree first, vision grounding fallback)
aoa desktop find-target --target "第二个结果" --app "Chrome"
aoa desktop click --target "保存按钮" --app "Notepad"
```

## Avatar Display Etiquette (Voice Mode)

- While running `snapshot` / `screenshot` / `click` / `type` / `steps`, Astrorder automatically keeps the holographic overlay yielded continuously across the entire voice turn so it never flickers or obscures captures.
- **Choose the right post-action form intentionally**: if the user asks to open a video site or read/browse content on screen, proactively call `aoa desktop avatar-display --mode hidden` (or `--mode mini`) so the full-screen sphere does NOT pop back over their content when your turn completes. Voice capture and TTS replies remain 100% live in both `mini` and `hidden` modes.

## Efficiency & Safety Guidelines

- On Cua Driver, pass `--pid` + `--window-id` (from `windows` or `app --mode launch`) and use `steps` to batch multi-step GUI sequences in a single call instead of looping one call per click/drag.
- Keep default `background` delivery first; only escalate to `--delivery foreground` or `--foreground-fallback` when the driver reports `background_unavailable` (e.g. custom drawing canvases or Electron content).
- Take a fresh `snapshot` (or `--since latest` diff) after UI transitions so element labels stay fresh.
- **High-Risk Safety Gate & Password Redaction**: Destructive shell commands are hard-denied. Password fields are automatically redacted (`[REDACTED_PASSWORD]`). Clicking high-risk controls (Send/发送/Delete/删除/Pay/支付/Submit/提交), pressing `Shift+Delete`, or typing newlines/Enter in IM/email windows pauses and highlights the target via Guide overlay until the user explicitly confirms (`--confirmed`).
- **Privacy Screen Masking**: Configured `excluded_apps` (e.g. 1Password, KeePass, Bitwarden) are pixel-blacked out on desktop screenshots automatically; use `--private-app <name>` to blackout everything outside one target app.
- **Emergency Stop (Double-Tap `Esc`) & Physical Takeover**: The user can double-tap `Esc` at any time—or simply move the mouse / press a key during foreground automation—to immediately yield control and release held modifier keys. If any command returns `desktop control aborted` or `desktop control paused: user took over`, **STOP all desktop automation immediately** and report to the user without retrying.
- If the plugin is set to `read_only` mode, only observation commands succeed; ask the user to switch mode in Astrorder **设置 → 功能与插件 → 电脑控制** if interaction is required.
