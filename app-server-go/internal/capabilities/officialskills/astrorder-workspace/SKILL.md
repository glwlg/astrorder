---
name: astrorder-workspace
description: Use when listing or creating Astrorder projects, agents, machines, or plugins.
---

# Astrorder Workspace & Plugins

Discovery of the Astrorder instance topology plus UI plugin control. Use the native CLI `astrorder-agent`, never MCP.

## Executable Location & Caller Identity

Use this installed skill's verified sibling executable: `<skill_dir>/scripts/astrorder-agent.exe` on Windows or `<skill_dir>/scripts/astrorder-agent` on Unix. Resolve `<skill_dir>` from the Agent's skill loader, never from cwd or an assumed PATH. In commands below, `astrorder-agent` means that exact executable.

Caller identity binding (`agent_id`, `connection_id`, `profile_name`, `runtime`) is resolved by the runtime:
- **Hermes**: Automatically discovers `<home>/astrorder-caller.json` and uses `HERMES_SESSION_ID`.
- **Codex**: Uses `CODEX_THREAD_ID` and resolves caller binding via `ASTRORDER_CALLER_CONFIG`.
  - Bash: `export ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH}}"`
  - PowerShell: `$env:ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH_WIN}}"`
- **Grok**: Uses runtime-provided `GROK_SESSION_ID` and caller binding via `ASTRORDER_CALLER_CONFIG`.
  - Bash: `export ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH}}"`
  - PowerShell: `$env:ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH_WIN}}"`
- **Antigravity**: Uses runtime-provided `ANTIGRAVITY_CONVERSATION_ID` and resolves caller binding automatically via sibling `astrorder-caller.json`.

The runtime derives the calling session; never pass, guess or persist a session id.

## Invocation Pattern

```bash
astrorder-agent invoke <capability> --input-file "<PATH_TO_INPUT.json>"
```

Read-only discovery capabilities take an empty object: write `{}` to a file and pass it.

## Discovery & Projects

```bash
astrorder-agent invoke catalog.list --input-file empty.json
astrorder-agent agents
astrorder-agent machines
astrorder-agent projects
astrorder-agent projects list [--tag "<TAG>"] [--office-only] [--query "<KEYWORD>"]
astrorder-agent projects create --workspace "<ABS_WORKSPACE_PATH>" [--name "<PROJECT_NAME>"] [--agent-id "<AGENT_ID>"] [--connection-id "<CONNECTION_ID>"] [--mkdir] [--tags "公司,重点"] [--office] [--sensitivity normal|high] [--shared-profile "<PROFILE_MD_PATH>"]
astrorder-agent projects rename --name "<NEW_DISPLAY_NAME>" [--workspace "<ABS_WORKSPACE_PATH>" | --project-key "<KEY>"] [--connection-id "<CONNECTION_ID>"]
astrorder-agent projects update [--project "<NAME_OR_KEY>" | --workspace "<ABS_WORKSPACE_PATH>" | --project-key "<KEY>"] [--name "<NEW_NAME>"] [--tags "公司,重点"] [--add-tags "公司"] [--remove-tags "旧标签"] [--office true|false] [--sensitivity normal|high] [--shared-profile "<PROFILE_MD_PATH>"]
```

- **Important domain separation**: `office_mode` (`办公` vs `开发`) only describes the workbench UI layout (document-centric vs code-centric) and MUST NOT be treated as the company/personal project boundary. Isolate company projects using custom business tags (e.g. `--tag 公司`) or explicit project allowlists.
- `catalog.list` returns every capability id with its input summary. Use it before invoking an unfamiliar capability.
- `agents` (`agents.list`) returns configured agents, including remote SSH agents.
- `machines` (`machines.list`) returns reachable machines (`local` and `ssh-...`) for delegation targets.
- `projects` / `projects list` (`projects.list`) returns all projects with live `session_count`, `last_active_at`, `tags`, `office_mode`, `category`, `sensitivity`, `shared_profile_paths`, and `effective_shared_profile_paths`.
- `projects create` (`projects.create`) registers a project workspace on Astrorder (idempotent per machine and normalized path) and optionally tags it or sets `sensitivity` / `shared_profile_paths`. When `--connection-id` / `--agent-id` are omitted, it inherits the verified caller's machine and agent. Pass `--mkdir` to create a missing directory on the local host (for remote/WSL hosts, create the directory on that machine first and register without `--mkdir`).
- `projects rename` (`projects.rename`) updates only the project's display name inside Astrorder without modifying the actual filesystem directory path.
- `projects update` (`projects.update`) updates display name, custom tags (`--tags` / `--add-tags` / `--remove-tags`), UI workbench mode (`--office true|false`), sensitivity level (`--sensitivity normal|high`), or project-level `shared_profile_paths`.

## Directory File Sentinel (`workspace.watch.*`)

Persistently watch local Windows or WSL/SSH directories for created/modified files (automatically ignoring temp/hidden files like `~$*.docx`, `*.tmp`, `.git` and coalescing rapid writes via debounce), silently pushing structured file events (including `hit_sensitivity`) to the default command-center session (`office:command_center`) or rule-level `--target-session-key`. Watchers automatically resume after App Server restarts:

```bash
astrorder-agent watch list
astrorder-agent watch add --path "<ABS_WATCH_DIR>" [--name "<LABEL>"] [--project "<PROJECT_NAME>"] [--connection-id "<CONNECTION_ID>"] [--debounce 4] [--target-session-key "<AGENT::SESSION>"] [--no-recursive] [--ignore "<PATTERN>"]
astrorder-agent watch remove --id <WATCH_ID>
```

## Cross-Agent Shared Preference Packs & High-Sensitivity Guardrail (`governance.*`)

Bind shared Markdown work preference files to custom business tags (e.g. `公司`) so both Antigravity and Codex child sessions automatically inherit the same decision criteria on turn 1 (opt-out with `--no-shared-profile`), and maintain global high-sensitivity wildcard rules (`sensitivity: high` auto-routes omitted `--agent-id` delegations to `codex` and blocks non-`codex` agents unless `--allow-non-masked` is passed):

```bash
astrorder-agent governance get
astrorder-agent governance set --tag "<BUSINESS_TAG>" --shared-profile "<ABS_PROFILE_MD_PATH>"
astrorder-agent governance set --add-sensitivity-rule "*保密协议*" --max-chars 6000
```

## Plugins (`plugins.*`)

```bash
astrorder-agent invoke plugins.list --input-file empty.json
astrorder-agent invoke plugins.configure --input-file configure.json
astrorder-agent invoke plugins.open --input-file open.json
astrorder-agent invoke plugins.close --input-file close.json
```

Configure or toggle a plugin:

```json
{"plugin_id": "browser", "enabled": true, "config": {}}
```

Open a plugin view or artifact:

```json
{
  "plugin_id": "monaco",
  "path": "app-server-go/internal/capabilities/official_delivery.go",
  "title": "Delivery"
}
```

`plugin_id` is one of `terminal`, `browser`, `gitdiff`, `filetree`, `sidechat`, `agentgraph`, `monaco`, `drawio`, `mermaid`, `excalidraw`, `diff`, `three`, `html`. Pass `path` for file-oriented viewers and `url` for browser/html. Omit `session_key` to target the calling session: the CLI fills it with the caller's own session key. An explicit `session_key` is allowed when the user wants a specific target and the server routes it; explicit null, empty or non-string values are rejected before sending.

Close a tab or collapse the sidecar:

```json
{"plugin_id": "monaco"}
```

```json
{"collapse": true}
```

## Extensions (`ext.*`)

Discover and invoke capabilities exposed by any enabled Astrorder built-in or third-party plugin (caller session workspace and SSH connection are automatically attached):

```bash
astrorder-agent ext list
astrorder-agent ext call <PLUGIN_ID> <CAPABILITY_ID> [--param key=value ...] [--json '<JSON_OBJECT>']
```

Always check `astrorder-agent ext list` (or the plugin's own installed skill) before assuming a plugin ID or capability name.

## Personal Todos (`todos.*`)

Silently manage personal todos in Astrorder's Action Inbox (`待办`) without popping desktop alerts:

```bash
astrorder-agent todos list [--status open|done|all] [--priority high|medium|low] [--project "<TAG>"] [--query "<KEYWORD>"]
astrorder-agent todos create --text "<TEXT>" [--priority high|medium|low] [--due YYYY-MM-DD] [--owner "<NAME>"] [--project "<TAG>"] [--note "<NOTE>"] [--linked-session "<KEY>"] [--source-path "<PATH>"] [--reminder-at "<RFC3339>"] [--recurrence daily|weekdays|weekly:mon|monthly:15]
astrorder-agent todos done --id <TODO_ID>
astrorder-agent todos update --id <TODO_ID> [--text "<TEXT>"] [--status open|done] [--priority high|medium|low] [--due "<DATE>"] [--note "<NOTE>"] [--linked-session "<KEY>"] [--source-path "<PATH>"] [--reminder-at "<RFC3339>"] [--recurrence "<RULE>"]
astrorder-agent todos feedback --id <TODO_ID> --decision accepted|fix_in_execution|out_of_scope [--reason "<NOTE>"] [--no-notify]
astrorder-agent todos feedbacks [--todo-id <TODO_ID>] [--decision <DECISION>] [--limit 50]
astrorder-agent todos delete --id <TODO_ID>
```

## Learning Radar (`learning.*`)

Inspect blind spots, submit Mentor Bot scan JSON results, or update mastery status & study notes:

```bash
astrorder-agent learning status [--status open|review_due|mastered]
astrorder-agent learning ingest --run-id <RUN_ID> --file <RESULT.json>
astrorder-agent learning update --topic-id <TOPIC_ID> --status mastered --notes "<SUMMARY>" --notes-file "<NOTE_PATH>"
astrorder-agent learning scan [--days 7]
```

## Rules

- Discover before assuming an agent id, machine id or plugin id.
- Plugin open/close instructs the UI; it does not prove a human saw the panel.
- Do not enable or reconfigure a plugin the user did not ask about.
