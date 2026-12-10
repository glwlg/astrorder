---
name: astrorder-browser
description: Use when controlling the Astrorder browser.
---

# Astrorder Browser Automation

Astrorder provides browser control capabilities enabling autonomous and interactive browsing in an integrated browser tab via the native CLI `astrorder-agent`.

## Executable Location & Caller Identity

Use this installed skill's verified sibling executable: `<skill_dir>/scripts/astrorder-agent.exe` on Windows or `<skill_dir>/scripts/astrorder-agent` on Unix. Resolve `<skill_dir>` from the Agent's skill loader, never from cwd or an assumed PATH. In commands below, `astrorder-agent` means that exact executable. Browser operations use CLI, not MCP.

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

### 1. Evaluate JavaScript (`browser eval`)
Evaluate JavaScript code directly in this session's browser tab using a UTF-8 script file:
```bash
astrorder-agent browser eval --script-file "<PATH_TO_SCRIPT.js>"
```
The script is evaluated via Chrome DevTools Protocol `Runtime.evaluate` on this session's tab.

### 2. Chrome DevTools Protocol (`browser.cdp`)
Execute raw CDP commands using an input JSON file:
```bash
astrorder-agent invoke browser.cdp --input-file "<PATH_TO_INPUT.json>"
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

### 3. Run Autonomous Browser Task (`browser.run`)
Run a bounded browsing task in this session's visible tab using the configured browser sub-engine (requires an OpenAI-compatible HTTP model such as DeepSeek/Qwen/OpenAI/local Ollama for `browser_use`, or a decision model for `jev_ultrafast`; does **not** support Agent key-less direct-connect):
```bash
astrorder-agent invoke browser.run --input-file "<PATH_TO_INPUT.json>"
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

### 4. Capture Screenshot (`browser.screenshot`)
Capture the current visible tab viewport as an image (automatically attaches multimodal `visual_guard` blocker verdict when a decision model is configured):
```bash
astrorder-agent invoke browser.screenshot --input-file "<PATH_TO_INPUT.json>"
```
Example `input.json`:
```json
{}
```

### 5. UI Visual Self-Check Gate (`browser.visual_check`)
Before delivering frontend/UI changes, run multimodal visual regression QA (checks layout overlap/crushing, text clipping, dark/light contrast, and blank/error renders) on the active tab or 1–4 screenshot files:
```bash
astrorder-agent browser visual-check --context "Batch SQL confirm modal" --viewport "desktop 1440x900 light"
astrorder-agent browser visual-check --image /tmp/before.png,/tmp/after.png --context "Dark mode contrast check"
```

## Best Practices
- `browser eval`, `browser.cdp`, and `browser.screenshot` work directly with **zero extra model API key or gateway required**.
- Prefer `browser eval --script-file <path>` for DOM querying and data extraction.
- For complex navigation and form workflows, you may try `browser.run`; if `browser.run` fails because no OpenAI-compatible HTTP model is configured (e.g., the user uses Agent key-less direct-connect), **automatically fall back to `browser eval`, `browser.cdp`, and `browser.screenshot`** to drive the page directly instead of stopping to ask the user for a gateway or API key.
- Verify visual outcomes using `browser.screenshot` and run `browser.visual_check` before handoff when changing layouts or themes; if `browser.visual_check` returns `skipped: true` (no decision model configured), simply inspect the screenshot yourself via `browser screenshot --output <path.png>` without asking the user to configure a gateway or decision model.
- Respect `visual_guard.requires_human_handoff`: if CAPTCHA, login wall, or UAC is detected, pause and ask the user to intervene.
- Respect user authorization; never print passwords, tokens, or security codes.
