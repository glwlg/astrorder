---
name: astrorder-desktop-control
description: Use when inspecting or automating native desktop applications and OS GUI on the host computer via Astrorder (screenshots, UI accessibility tree snapshots, clicks, typing, keyboard shortcuts, window switching, clipboard). Prefer CLI/APIs or astrorder-browser for web pages before falling back to desktop GUI control.
---

# Astrorder Desktop Control Plugin

Inspect and operate native desktop applications on the Astrorder host machine through a platform-abstracted GUI automation driver (powered by `CursorTouch/Windows-MCP` on Windows). Works transparently even when your agent runs inside WSL or over SSH.

## When to Use (Capability Priority Ladder)

1. **CLI / File / API first**: Always prefer shell commands, file editing, or domain plugins when available.
2. **Browser pages -> `astrorder-browser`**: For web applications, prefer `astrorder-browser` over OS-level clicking.
3. **Native desktop apps -> `astrorder-desktop-control`**: Use this skill for desktop software (ERP/IM/IDE/Office/dialogs), visual verification, or cross-app GUI workflows.
4. **UIA Snapshot + Label first, Coordinates second**: Start with `snapshot` to read the accessibility tree and element `label` numbers. Prefer `--param label=<N>` over raw `--param loc=x,y` whenever a label is available.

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
# Check platform, driver version, mode (interactive / read_only), and blocked shortcuts
aoa desktop status

# List monitors, bounds, resolution, DPI, and scale
aoa desktop displays

# Capture accessibility UI tree + interactive element labels (pass --region l,t,r,b to crop & save tokens)
aoa desktop snapshot
aoa desktop snapshot --vision --region 0,0,1280,800

# Capture fast screenshot (saved automatically to a local file path; --region overrides --display)
aoa desktop screenshot
aoa desktop screenshot --annotation --region 100,100,900,700 -o /tmp/desktop.png

# Run multimodal UI visual QA self-check on a screenshot file or fresh desktop capture
aoa desktop visual-check --context "Settings modal layout check"
aoa desktop visual-check --image /tmp/desktop.png --viewport "desktop 1440x900 light"
```

**Viewing Screenshots & Visual Guard**: Whenever `screenshot` or `snapshot --vision` returns images, `aoa` automatically writes each image to disk and replaces base64 data with `images[i].saved_path`. When a multimodal decision model is configured, Astrorder also attaches `visual_guard` (`blocker`, `page_state`, `requires_human_handoff`, `summary`) so you immediately detect CAPTCHAs, login walls, UAC dialogs, or crash screens before clicking blindly. Use `visual-check` to catch crushed rows, text clipping, or broken dark-mode contrast before handoff; if `visual-check` returns `skipped: true` (no decision model configured), simply inspect the returned screenshot image yourself without asking the user to configure a gateway or decision model.

## Interaction Commands (Requires `interactive` Mode)

```bash
# Launch, switch to, or resize a window
aoa desktop app --mode switch --name "Notepad"
aoa desktop app --mode launch --name "Calculator"
aoa desktop app --mode resize --name "Notepad" --window-loc 100,100 --window-size 1200,800

# Click by UI element label (preferred) or coordinates [x,y]
aoa desktop click --label 12
aoa desktop click --loc 640,480 --button left --clicks 1

# Type text into an element or coordinate (Windows-MCP 0.9+ reads back the field & warns on focus loss)
aoa desktop type --label 15 --text "hello world" --clear --enter

# Batch-fill multiple inputs or multi-select multiple items in one round-trip
aoa desktop multi-edit --labels '[[12,"Alice"],[14,"alice@example.com"]]'
aoa desktop multi-select --labels 3,5,7

# Scroll vertically or horizontally
aoa desktop scroll --label 8 --direction down --wheels 3

# Hover or drag mouse
aoa desktop move --loc 500,300
aoa desktop move --drag --from-loc 200,200 --loc 600,400

# Send keyboard shortcut (dangerous combos blocked by Astrorder policy)
aoa desktop shortcut --keys ctrl+s

# Wait fixed seconds (decimals allowed, e.g. 0.5) or poll for a UI condition
aoa desktop wait --duration 0.5
aoa desktop wait --condition text_exists --text "Saved" --timeout 10

# Read or write clipboard
aoa desktop clipboard --mode get
aoa desktop clipboard --mode set --text "copied text"

# Control Astrorder Desktop Holographic Avatar display mode (safe even in read_only mode!)
# Modes: fullscreen | mini | hidden | status
aoa desktop avatar-display --mode mini --corner bottom_right --reason "后台播放音乐，保持角落轻陪伴"
aoa desktop avatar-display --mode hidden --reason "打开视频网站观看视频，完全隐藏画面并保持语音待命"
aoa desktop avatar-display --mode fullscreen --reason "回到全屏语音交流"
aoa desktop avatar-display --mode status
```

## Avatar Display Etiquette (Voice Mode)

- While running `snapshot` / `screenshot` / `click` / `type`, Astrorder automatically keeps the holographic overlay yielded continuously across the entire voice turn so it never flickers or obscures captures.
- **Choose the right post-action form intentionally**: if the user asks to open a video site (e.g. Bilibili / YouTube) or read/browse content on screen, proactively call `aoa desktop avatar-display --mode hidden` (or `--mode mini`) so the full-screen sphere does NOT pop back over their video when your turn completes. Voice capture and TTS replies remain 100% live in both `mini` and `hidden` modes.

## Efficiency & Safety Guidelines

- Prefer `--region l,t,r,b` or `--display 0` on multi-monitor / 4K desktops to cut screenshot latency and vision tokens.
- Prefer `multi-edit` / `multi-select` when filling multiple form fields or selecting multiple items instead of looping one call per field.
- `desktop type` automatically reads back field text and alerts on focus drift in Windows-MCP 0.9+ — avoid redundant follow-up screenshots unless visual layout verification is needed.
- Take a fresh `snapshot` before clicking or typing after any window transition so element `label` IDs are up to date.
- Before triggering irreversible actions (sending messages/emails, deleting files, submitting payments/forms, closing unsaved work), verify the target element visually and confirm with the user if intent is ambiguous.
- If the plugin is set to `read_only` mode, only observation commands succeed; ask the user to switch mode in Astrorder **设置 → 功能与插件 → 电脑控制** if interaction is required.
