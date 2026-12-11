---
name: astrorder-sessions
description: Use when managing or delegating Astrorder sessions, schedules, bots, or personal todos (待办).
---

# Astrorder Session Management & Swarm Collaboration

Astrorder provides autonomous multi-agent session lifecycle management and delegation via the native CLI `aoa`.

## Executable Location & Caller Identity

Use this installed skill's verified sibling executable: `<skill_dir>/scripts/aoa.exe` on Windows or `<skill_dir>/scripts/aoa` on Unix. Resolve `<skill_dir>` from the Agent's skill loader, never from cwd or an assumed PATH. In commands below, `aoa` means that exact executable. Call it directly in the terminal, without Python/subprocess wrappers; execute spawn and read in separate terminal calls. Session commands use CLI, not MCP.
Caller identity binding (`agent_id`, `connection_id`, `profile_name`, `runtime`) is resolved by the runtime:
- **Hermes**: Automatically discovers `<home>/astrorder-caller.json` and uses `HERMES_SESSION_ID`.
- **Codex**: Uses `CODEX_THREAD_ID` and resolves caller binding via `ASTRORDER_CALLER_CONFIG`.
  - Bash: `export ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH}}"`
  - PowerShell: `$env:ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH_WIN}}"`
- **Grok**: Uses runtime-provided `GROK_SESSION_ID` and caller binding via `ASTRORDER_CALLER_CONFIG`.
  - Bash: `export ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH}}"`
  - PowerShell: `$env:ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH_WIN}}"`
- **Antigravity**: Uses runtime-provided `ANTIGRAVITY_CONVERSATION_ID` and resolves caller binding automatically via sibling `astrorder-caller.json`.

**Sandbox note**: `aoa` reads its sibling `.token` credential file outside the project workspace and connects to the local/gateway Astrorder HTTP API. In sandboxed terminal runtimes (e.g. Antigravity Standard Sandbox Mode), the first sandboxed run may fail with `Missing Astrorder agent token (ASTRORDER_AGENT_TOKEN or .token)` or a network error because the sandbox hides `.token` and blocks network access—retry the exact command outside the sandbox (`BypassSandbox: true`) rather than treating it as unconfigured credentials or missing permissions.

Session IDs come dynamically from the runtime. Do not read, print, set, forward, guess, or persist session-ID variables; let the CLI resolve and verify the caller. The four-field caller file is static identity configuration, not authentication. Never copy another Agent's identity or credentials. Missing configuration is an error; do not choose identity by recency, workspace, or the only active session.

## Session Lifecycle Commands

### 1. Discover Agents, Projects & Sessions
- Discover available agents:
  ```bash
  aoa agents
  ```
- List, create, or rename Astrorder projects (display name only, never moves disk paths):
  ```bash
  aoa projects
  aoa projects create --workspace "<ABS_WORKSPACE_PATH>" [--name "<PROJECT_NAME>"] [--agent-id "<AGENT_ID>"] [--connection-id "<CONNECTION_ID>"] [--mkdir]
  aoa projects rename --name "<NEW_DISPLAY_NAME>" [--workspace "<ABS_WORKSPACE_PATH>" | --project-key "<KEY>"]
  ```
- List visible active sessions:
  ```bash
  aoa sessions list
  ```
- Search sessions by query:
  ```bash
  aoa sessions search "<query>"
  ```

### 2. Spawn Sub-Task (Delegation)
Delegate a focused sub-task to an autonomous agent session:
```bash
aoa sessions spawn --operation-id <UNIQUE_OP_ID> --agent-id <TARGET_AGENT> --prompt "<INSTRUCTION>"
```
Optional flags:
- `--title "<TITLE>"`: Human-readable session title.
- `--workspace "<PATH>"`: Working directory for target agent (defaults to resolved project workspace when `--project` is supplied).
- `--project "<PROJECT_NAME_OR_KEY>"`: Bind the child session to a sidebar project group (e.g. `billing`, `data-platform`, `k8s`, or canonical `project_key`).
- `--prompt-file "<PATH>"`: Path to file containing long prompt.
- `--model <MODEL>`, `--provider <PROVIDER>`, `--effort <EFFORT>`: Explicit model preferences when needed.
- `--attach "<PATH>"` (repeatable/comma-separated): Optional file paths evaluated by the high-sensitivity masking-gateway guardrail.
- `--allow-non-masked`: Explicit override if a high-sensitivity task must run on a non-`codex` agent (without it, non-`codex` delegation on high-sensitivity targets is blocked with the matched rules and suggested `codex` agent ID).
- `--no-shared-profile`: Skip automatic injection of bound project/tag shared work preference packs into the first prompt.
- `--notify-on-complete` (optional `--watch-timeout <SECONDS>`, default 1800): Automatically watch the child session in the background and wake this caller session with the child's key, title, and final assistant reply summary when it finishes (`idle`) or fails, avoiding manual polling loops.

When high-sensitivity rules (`sensitivity: high`) hit on workspace, prompt, attachment paths, or project settings, omitting `--agent-id` automatically routes delegation to an available `codex` agent (masking gateway). Otherwise specify `--agent-id` explicitly.

For the same configured Agent, omitting workspace inherits the verified caller workspace (or the `--project` workspace if specified). For a different Agent, specify a path valid on its machine (or pass `--project` for a registered project on that machine). Give each child the goal, constraints, and expected output; let it load its own skills. Do not put CLI commands, executable paths, caller identity, or credentials into child prompts. Fork, handoff, and derivation alone are not collaboration relationships.

On timeout or disconnection, retry with exactly the same operation ID. Never create a new ID while the previous outcome is uncertain. Consult `--help` before adding options not described here.

### 3. Auto-Wakeup Watch & Read Session Messages
- Prefer `--notify-on-complete` on `sessions spawn`, or register a completion watch on any running child session:
  ```bash
  aoa sessions watch --key <CHILD_KEY> [--timeout 1800]
  aoa sessions watches
  aoa sessions unwatch --key <CHILD_KEY>
  ```
  When the watched child session finishes its turn (`idle` with final assistant reply) or terminates abnormally, Astrorder automatically delivers a callback summary message back into the caller session.
- Read conversation history and responses directly from a child session:
  ```bash
  aoa sessions read --key <KEY>
  ```
- Generate a read-only cross-project shadow-learning daily digest across active non-ephemeral sessions (filter by custom business tag such as `--tag 公司` and/or explicit `--project` allowlist; never treat `office_mode` / `办公` as the company domain):
  ```bash
  aoa sessions digest [--tag "<TAG>"] [--project "<PROJECT1>,<PROJECT2>"] [--since 24h|7d|<RFC3339>] [--limit 30] [--max-chars-per-session 1200]
  ```
  Automatically strips verbose tool outputs, thinking blocks, and long pasted logs, returning per-project `user_highlights` and final `assistant_summary`.
Spawn returns the child in `session`; use `session.key` (or `session.agent_id + "::" + session.id`). Read returns messages in `items` with `role` and `text`; keep reading until the actual child final assistant reply arrives. An accepted receipt or operation stage `completed` only acknowledges dispatch, not model reasoning completion. A marker quoted in a user prompt or tool output is not an assistant result. Use `--limit <N>` and `--before <CURSOR>` to paginate; do not probe nonexistent or unrelated keys to learn the format.

### 4. Send Message to Session
Send follow-up instructions to an existing session:
```bash
aoa sessions send --key <KEY> --text "<INSTRUCTION>"
```

### 5. Swarm Tree & Topology Inspection
Inspect parent-child session hierarchy and swarm execution graph:
```bash
aoa sessions tree [--key <ROOT_KEY>]
```

### 6. Interrupt, Handoff, Archive or Delete Session
- Interrupt a running turn:
  ```bash
  aoa sessions stop --key <KEY>
  ```
- Hand off an idle session to a fresh session (same agent by default, migrating bound schedules and archiving the source session by default):
  ```bash
  aoa sessions handoff --key <KEY> [--target-agent-id <TARGET_AGENT>] [--provider <PROVIDER>] [--model <MODEL>] [--effort <EFFORT>] [--operation-id <OP_ID>] [--no-archive] [--no-migrate-schedules]
  ```
- Archive / unarchive idle sessions (closes live worker RAM while preserving history and token stats):
  ```bash
  aoa sessions archive --key <KEY> [--key <KEY2> ...]
  aoa sessions unarchive --key <KEY> [--key <KEY2> ...]
  ```
- Clean up runtime resources:
  ```bash
  aoa sessions delete --key <KEY>
  ```

Interrupt or delete only within the user's authorized scope. Keep exact composite keys intact; never target unrelated working sessions or restart a runtime to make an operation succeed.

### 7. Self-Scheduled Tasks (Session-Bound Timers & Crons)
Any session (whether a regular session or a Bot session) can create, inspect, pause/resume, or delete persistent Astrorder scheduled tasks bound strictly to **its own current session**. When triggered, Astrorder automatically sends `--prompt` back into this session, persists schedules across restarts, and displays them live in the Astrorder UI.

- List scheduled tasks on this session:
  ```bash
  aoa schedules list
  ```
- Create a one-shot relative timer (e.g. remind/check in 10 minutes) or exact timestamp:
  ```bash
  aoa schedules create --name "检查部署结果" --in 10m --when-busy queue --prompt "检查发布状态并向用户汇报"
  aoa schedules create --name "定时提醒" --run-at "2026-11-26T18:00:00+08:00" --prompt "执行预定操作"
  ```
- Create a recurring interval, daily, weekly, or cron schedule:
  ```bash
  aoa schedules create --name "每30分钟巡检" --interval 30 --when-busy skip --prompt "检查关键指标与告警"
  aoa schedules create --name "每日早报" --daily 09:00 --timezone Asia/Shanghai --prompt "汇总昨日进展与今日待办"
  aoa schedules create --name "工作日晨检" --weekly 09:30 --weekdays mon-fri --timezone Asia/Shanghai --prompt "执行工作日例行巡检"
  aoa schedules create --name "整点巡检" --cron "0 9-18 * * 1-5" --timezone Asia/Shanghai --prompt "执行整点健康检查"
  ```
- Pause, resume, or edit an existing schedule on this session:
  ```bash
  aoa schedules update --id <SCHEDULE_ID> --enabled false
  aoa schedules update --id <SCHEDULE_ID> --enabled true --interval 60
  ```
- Delete / cancel a schedule on this session:
  ```bash
  aoa schedules delete --id <SCHEDULE_ID>
  ```
Optional flags on `create`/`update`: `--prompt-file <PATH>`, `--timezone <IANA_OR_Local>`, `--when-busy <skip|queue>`, `--misfire-policy <grace_once|skip|run_once>`, `--misfire-grace-sec <SECONDS>`. Schedules are strictly scoped to the verified caller session and cannot target another session.

### 8. Personal Todos (Action Inbox / 个人待办)
Create, list, update, complete, calibrate, or delete todos in Astrorder's Action Inbox (`待办`, silent writes; pass `--include-meetings` to include meeting action items):

```bash
aoa todos list [--include-meetings] [--source personal|meeting|all] [--status open|done|all] [--priority high|medium|low] [--owner "<NAME>"] [--project "<TAG>"] [--query "<KEYWORD>"]
aoa todos create --text "周五前提交差旅报销" [--priority high|medium|low] [--due 2026-12-11] [--owner "<NAME>"] [--project "<TAG>"] [--note "<CONTEXT>"] [--linked-session "<AGENT::SESSION>"] [--source-path "<DOC_PATH>"] [--reminder-at "2026-12-11T09:30:00+08:00"] [--reminder-channel wechat|dingtalk|telegram|none] [--recurrence daily|weekdays|weekly:mon|weekly:fri|monthly:15]
aoa todos done --id <TODO_OR_ACTION_ID>
aoa todos update --id <TODO_OR_ACTION_ID> [--text "<TEXT>"] [--status open|done] [--priority high|medium|low] [--owner "<NAME>"] [--due "<YYYY-MM-DD>"] [--note "<NOTE>"] [--reminder-at "<RFC3339>"] [--recurrence "<RULE>"]
aoa todos feedback --id <TODO_OR_ACTION_ID> --decision accepted|fix_in_execution|out_of_scope [--reason "<NOTE>"] [--no-notify]
aoa todos delete --id <TODO_OR_ACTION_ID>
```
Use `todos` for human action items in the user's inbox; use `schedules` when Astrorder should automatically wake up and prompt this Agent on a timer/cron.

### 9. Bots (Workspace-Backed Domain Bots)
Discover and invoke registered Bots (each Bot owns its dedicated workspace, `AGENTS.md`, and `.agents/skills/`):
```bash
aoa bots list
aoa bots invoke --bot <BOT_SLUG_OR_NAME> --operation-id <UNIQUE_OP_ID> --title "<JOB_TITLE>" --prompt "<SELF_CONTAINED_BRIEF>" [--attach "<PATH1>,<PATH2>"]
```
Give the Bot a concise, self-contained brief and attach key reference files when helpful, then follow up with `aoa sessions read --key <BOT_JOB_SESSION_KEY>` until the Bot finishes.

### 10. Domain & Plugin Skills (Load On Demand)
Keep context lean: domain and plugin capabilities live in their own separate skills using this same `aoa` executable (load them only when needed, or inspect via `aoa <group> --help` / `aoa catalog`):
- **Noosphere / 识海 (`aoa mind`)**: `astrorder-noosphere` (enabled with `workspace-noosphere` plugin)
- **Recorded Meetings (`aoa meetings`)**: `astrorder-meetings` (enabled with `workspace-meetings` plugin)
- **Learning Radar (`aoa learning`)**: `astrorder-learning-radar` (enabled with `workspace-learning-radar` plugin)
- **Workspace, Plugins & Extensions (`aoa ext` / `plugins.*`)**: `astrorder-workspace`
- **Other official modules**: `astrorder-browser`, `astrorder-desktop-control`, `astrorder-blackboard`, `astrorder-swarm`, `astrorder-monitor`, `astrorder-secrets`
