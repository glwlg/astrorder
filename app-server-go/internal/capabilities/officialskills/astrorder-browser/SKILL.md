---
name: astrorder-browser
description: Use when controlling the Astrorder browser.
---

# Astrorder Browser Automation

Astrorder provides browser control capabilities enabling autonomous and interactive browsing in an integrated browser tab via the native CLI `aoa`.

## Executable Location & Caller Identity

Use this installed skill's verified sibling executable: `<skill_dir>/scripts/aoa.exe` on Windows or `<skill_dir>/scripts/aoa` on Unix. Resolve `<skill_dir>` from the Agent's skill loader, never from cwd or an assumed PATH. In commands below, `aoa` means that exact executable. Browser operations use CLI, not MCP.

Official skill distribution automatically installs the destination-platform CLI, caller binding, and private connection configuration. Run the sibling executable directly: it reads the service URL, authentication and caller path from its own installation. Do not ask the user to copy tokens or install the CLI first. If the host address or authentication changes, redistribute the skill to refresh the configuration. Explicit environment overrides take precedence; stale overrides should be removed.

Caller identity binding (`agent_id`, `connection_id`, `profile_name`, `runtime`) is resolved by the runtime:
- **Hermes**: Automatically discovers `<home>/astrorder-caller.json` and uses `HERMES_SESSION_ID`.
- **Codex**: Uses `CODEX_THREAD_ID` and resolves caller binding via `ASTRORDER_CALLER_CONFIG`.
  - Bash: `export ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH}}"`
  - PowerShell: `$env:ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH_WIN}}"`
- **Grok**: Uses runtime-provided `GROK_SESSION_ID` and caller binding via `ASTRORDER_CALLER_CONFIG`.
  - Bash: `export ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH}}"`
  - PowerShell: `$env:ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH_WIN}}"`
- **Antigravity**: Uses runtime-provided `ANTIGRAVITY_CONVERSATION_ID` and resolves caller binding automatically via sibling `astrorder-caller.json`.

Session IDs come dynamically from the runtime. Do not read, print, set, forward, guess, or persist session-ID variables; let the CLI resolve and verify the caller. Never guess session identity from recency, workspace, or another active session.

## Browser Commands

### 1. Built-in Common Actions (Zero Extra API Key — Preferred)
Use the built-in subcommands directly without writing temporary `.js` or `.json` files:

```bash
# Open a URL (auto-adopts a matching unowned logged-in tab without reloading when already on that site;
# add --new-tab to force a fresh tab, or --no-adopt to disable auto-adoption)
aoa browser open --url "https://example.com"

# Inspect visible text + numbered interactive elements (refs e1, e2, ...)
aoa browser snapshot [--selector "#main"] [--max-elements 80]

# Click by snapshot ref, CSS selector, visible text, or coordinates
aoa browser click --ref e3
aoa browser click --text "提交"
aoa browser click --selector "#submit-btn"

# Fill input/textarea/select (clears first by default; add --submit to press Enter)
aoa browser fill --ref e2 --value "hello" --submit
aoa browser fill --label "搜索" --value "astrorder"

# Keyboard, scroll, wait, history, tabs (including adopting/detaching unowned tabs), and diagnostics
aoa browser press --key "Enter"             # or Escape, Tab, Control+a
aoa browser scroll --direction down --amount 600
aoa browser wait --text "加载完成" --timeout 15000
aoa browser tabs                            # returns both owned `tabs` and available `unowned_tabs`
aoa browser tabs --adopt <target_id>        # adopt an existing unowned tab without reloading (preserves login!)
aoa browser tabs --adopt-url "https://..."  # adopt the best matching unowned tab without reloading
aoa browser tabs --detach <target_id>       # release ownership without closing the user's browser tab
aoa browser tabs [--new "https://example.com" | --select <id> | --close <id>]
aoa browser diagnostics
aoa browser back | forward | reload
```

### 2. Evaluate JavaScript (`browser eval`)
Evaluate inline JavaScript or a UTF-8 script file via CDP `Runtime.evaluate`:
```bash
aoa browser eval --expr "document.title"
aoa browser eval --script-file "<PATH_TO_SCRIPT.js>"
```

### 3. Chrome DevTools Protocol (`browser.cdp`)
Execute raw CDP commands using an input JSON file:
```bash
aoa invoke browser.cdp --input-file "<PATH_TO_INPUT.json>"
```
Example `input.json`:
```json
{
  "method": "Runtime.evaluate",
  "params": {
    "expression": "document.title",
    "returnByValue": true
  }
}
```

### 4. Run Autonomous Browser Task (`browser.run`)
Run a bounded browsing task in this session's visible tab using the configured browser sub-engine (requires an OpenAI-compatible HTTP model such as DeepSeek/Qwen/OpenAI/local Ollama for `browser_use`, or a decision model for `jev_ultrafast`; does **not** support Agent key-less direct-connect):
```bash
aoa invoke browser.run --input-file "<PATH_TO_INPUT.json>"
```
Example `input.json`:
```json
{
  "url": "https://example.com",
  "goal": "Read visible content and confirm page title",
  "max_steps": 30,
  "include_screenshot": true
}
```

### 5. Capture Screenshot (`browser.screenshot`)
Capture the current visible tab viewport as an image (automatically attaches multimodal `visual_guard` blocker verdict when a decision model is configured):
```bash
aoa browser screenshot --output "/tmp/page.png"
```

### 6. UI Visual Self-Check Gate (`browser.visual_check`)
Before delivering frontend/UI changes, run multimodal visual regression QA (checks layout overlap/crushing, text clipping, dark/light contrast, and blank/error renders) on the active tab or 1–4 screenshot files:
```bash
aoa browser visual-check --context "Batch SQL confirm modal" --viewport "desktop 1440x900 light"
aoa browser visual-check --image /tmp/before.png,/tmp/after.png --context "Dark mode contrast check"
```

## Best Practices
- Built-in `browser open / snapshot / click / fill / press / scroll / wait / tabs / diagnostics / eval / screenshot` all work directly with **zero extra model API key or gateway required**.
- **Adopt pre-logged-in tabs instead of forcing re-login**: `aoa browser open --url <url>` and `browser.run` automatically adopt an existing unowned same-origin tab (skipping reload when the tab is already on that site root or exact URL so per-tab `sessionStorage` / SPA login state stays intact). When the user says they already logged in — or an SSO redirect changed the domain — run `aoa browser tabs` first to inspect `unowned_tabs`, then call `aoa browser tabs --adopt <target_id>` to take over that exact tab without reloading. Use `aoa browser tabs --detach <target_id>` if you need to hand a tab back without closing it.
- Start interactive flows with `browser open` + `browser snapshot`, then drive elements using `--ref eN` (re-run `browser snapshot` after page navigations).
- Use `browser eval --expr "..."` for quick one-line queries and `--script-file <path>` for multi-line DOM extraction.
- For complex autonomous multi-step workflows, you may try `browser.run`; if `browser.run` fails because no OpenAI-compatible HTTP model is configured (e.g., the user uses Agent key-less direct-connect), **automatically fall back to the built-in `browser` commands** instead of stopping to ask the user for a gateway or API key.
- Verify visual outcomes using `browser screenshot --output <path.png>` and run `browser visual-check` before handoff when changing layouts or themes; if `browser visual-check` returns `skipped: true` (no decision model configured), simply inspect the saved screenshot yourself.
- Respect `visual_guard.requires_human_handoff`: if CAPTCHA, login wall, or UAC is detected, pause and ask the user to intervene.
- Respect user authorization; never print passwords, tokens, or security codes.
