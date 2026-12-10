---
name: astrorder-sessions
description: Use when managing or delegating Astrorder sessions, schedules, bots, or personal todos (待办).
---

# Astrorder Session Management & Swarm Collaboration

Astrorder provides autonomous multi-agent session lifecycle management and delegation via the native CLI `astrorder-agent`.

## Executable Location & Caller Identity

Use this installed skill's verified sibling executable: `<skill_dir>/scripts/astrorder-agent.exe` on Windows or `<skill_dir>/scripts/astrorder-agent` on Unix. Resolve `<skill_dir>` from the Agent's skill loader, never from cwd or an assumed PATH. In commands below, `astrorder-agent` means that exact executable. Call it directly in the terminal, without Python/subprocess wrappers; execute spawn and read in separate terminal calls. Session commands use CLI, not MCP.
Caller identity binding (`agent_id`, `connection_id`, `profile_name`, `runtime`) is resolved by the runtime:
- **Hermes**: Automatically discovers `<home>/astrorder-caller.json` and uses `HERMES_SESSION_ID`.
- **Codex**: Uses `CODEX_THREAD_ID` and resolves caller binding via `ASTRORDER_CALLER_CONFIG`.
  - Bash: `export ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH}}"`
  - PowerShell: `$env:ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH_WIN}}"`
- **Grok**: Uses runtime-provided `GROK_SESSION_ID` and caller binding via `ASTRORDER_CALLER_CONFIG`.
  - Bash: `export ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH}}"`
  - PowerShell: `$env:ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH_WIN}}"`
- **Antigravity**: Uses runtime-provided `ANTIGRAVITY_CONVERSATION_ID` and resolves caller binding automatically via sibling `astrorder-caller.json`.

**Sandbox note**: `astrorder-agent` reads its sibling `.token` credential file outside the project workspace and connects to the local/gateway Astrorder HTTP API. In sandboxed terminal runtimes (e.g. Antigravity Standard Sandbox Mode), the first sandboxed run may fail with `Missing Astrorder agent token (ASTRORDER_AGENT_TOKEN or .token)` or a network error because the sandbox hides `.token` and blocks network access—retry the exact command outside the sandbox (`BypassSandbox: true`) rather than treating it as unconfigured credentials or missing permissions.

Session IDs come dynamically from the runtime. Do not read, print, set, forward, guess, or persist session-ID variables; let the CLI resolve and verify the caller. The four-field caller file is static identity configuration, not authentication. Never copy another Agent's identity or credentials. Missing configuration is an error; do not choose identity by recency, workspace, or the only active session.

## Session Lifecycle Commands

### 1. Discover Agents, Projects & Sessions
- Discover available agents:
  ```bash
  astrorder-agent agents
  ```
- List, create, or rename Astrorder projects (display name only, never moves disk paths):
  ```bash
  astrorder-agent projects
  astrorder-agent projects create --workspace "<ABS_WORKSPACE_PATH>" [--name "<PROJECT_NAME>"] [--agent-id "<AGENT_ID>"] [--connection-id "<CONNECTION_ID>"] [--mkdir]
  astrorder-agent projects rename --name "<NEW_DISPLAY_NAME>" [--workspace "<ABS_WORKSPACE_PATH>" | --project-key "<KEY>"]
  ```
- List visible active sessions:
  ```bash
  astrorder-agent sessions list
  ```
- Search sessions by query:
  ```bash
  astrorder-agent sessions search "<query>"
  ```

### 2. Spawn Sub-Task (Delegation)
Delegate a focused sub-task to an autonomous agent session:
```bash
astrorder-agent sessions spawn --operation-id <UNIQUE_OP_ID> --agent-id <TARGET_AGENT> --prompt "<INSTRUCTION>"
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
  astrorder-agent sessions watch --key <CHILD_KEY> [--timeout 1800]
  astrorder-agent sessions watches
  astrorder-agent sessions unwatch --key <CHILD_KEY>
  ```
  When the watched child session finishes its turn (`idle` with final assistant reply) or terminates abnormally, Astrorder automatically delivers a callback summary message back into the caller session.
- Read conversation history and responses directly from a child session:
  ```bash
  astrorder-agent sessions read --key <KEY>
  ```
- Generate a read-only cross-project shadow-learning daily digest across active non-ephemeral sessions (filter by custom business tag such as `--tag 公司` and/or explicit `--project` allowlist; never treat `office_mode` / `办公` as the company domain):
  ```bash
  astrorder-agent sessions digest [--tag "<TAG>"] [--project "<PROJECT1>,<PROJECT2>"] [--since 24h|7d|<RFC3339>] [--limit 30] [--max-chars-per-session 1200]
  ```
  Automatically strips verbose tool outputs, thinking blocks, and long pasted logs, returning per-project `user_highlights` and final `assistant_summary`.
Spawn returns the child in `session`; use `session.key` (or `session.agent_id + "::" + session.id`). Read returns messages in `items` with `role` and `text`; keep reading until the actual child final assistant reply arrives. An accepted receipt or operation stage `completed` only acknowledges dispatch, not model reasoning completion. A marker quoted in a user prompt or tool output is not an assistant result. Use `--limit <N>` and `--before <CURSOR>` to paginate; do not probe nonexistent or unrelated keys to learn the format.

### 4. Send Message to Session
Send follow-up instructions to an existing session:
```bash
astrorder-agent sessions send --key <KEY> --text "<INSTRUCTION>"
```

### 5. Swarm Tree & Topology Inspection
Inspect parent-child session hierarchy and swarm execution graph:
```bash
astrorder-agent sessions tree [--key <ROOT_KEY>]
```

### 6. Interrupt, Handoff, Archive or Delete Session
- Interrupt a running turn:
  ```bash
  astrorder-agent sessions stop --key <KEY>
  ```
- Hand off an idle session to a fresh session (same agent by default, migrating bound schedules and archiving the source session by default):
  ```bash
  astrorder-agent sessions handoff --key <KEY> [--target-agent-id <TARGET_AGENT>] [--provider <PROVIDER>] [--model <MODEL>] [--effort <EFFORT>] [--operation-id <OP_ID>] [--no-archive] [--no-migrate-schedules]
  ```
- Archive / unarchive idle sessions (closes live worker RAM while preserving history and token stats):
  ```bash
  astrorder-agent sessions archive --key <KEY> [--key <KEY2> ...]
  astrorder-agent sessions unarchive --key <KEY> [--key <KEY2> ...]
  ```
- Clean up runtime resources:
  ```bash
  astrorder-agent sessions delete --key <KEY>
  ```

Interrupt or delete only within the user's authorized scope. Keep exact composite keys intact; never target unrelated working sessions or restart a runtime to make an operation succeed.

### 7. Self-Scheduled Tasks (Session-Bound Timers & Crons)
Any session (whether a regular session or a Bot session) can create, inspect, pause/resume, or delete persistent Astrorder scheduled tasks bound strictly to **its own current session**. When triggered, Astrorder automatically sends `--prompt` back into this session, persists schedules across restarts, and displays them live in the Astrorder UI.

- List scheduled tasks on this session:
  ```bash
  astrorder-agent schedules list
  ```
- Create a one-shot relative timer (e.g. remind/check in 10 minutes) or exact timestamp:
  ```bash
  astrorder-agent schedules create --name "检查部署结果" --in 10m --when-busy queue --prompt "检查发布状态并向用户汇报"
  astrorder-agent schedules create --name "定时提醒" --run-at "2026-11-26T18:00:00+08:00" --prompt "执行预定操作"
  ```
- Create a recurring interval, daily, weekly, or cron schedule:
  ```bash
  astrorder-agent schedules create --name "每30分钟巡检" --interval 30 --when-busy skip --prompt "检查关键指标与告警"
  astrorder-agent schedules create --name "每日早报" --daily 09:00 --timezone Asia/Shanghai --prompt "汇总昨日进展与今日待办"
  astrorder-agent schedules create --name "工作日晨检" --weekly 09:30 --weekdays mon-fri --timezone Asia/Shanghai --prompt "执行工作日例行巡检"
  astrorder-agent schedules create --name "整点巡检" --cron "0 9-18 * * 1-5" --timezone Asia/Shanghai --prompt "执行整点健康检查"
  ```
- Pause, resume, or edit an existing schedule on this session:
  ```bash
  astrorder-agent schedules update --id <SCHEDULE_ID> --enabled false
  astrorder-agent schedules update --id <SCHEDULE_ID> --enabled true --interval 60
  ```
- Delete / cancel a schedule on this session:
  ```bash
  astrorder-agent schedules delete --id <SCHEDULE_ID>
  ```
Optional flags on `create`/`update`: `--prompt-file <PATH>`, `--timezone <IANA_OR_Local>`, `--when-busy <skip|queue>`, `--misfire-policy <grace_once|skip|run_once>`, `--misfire-grace-sec <SECONDS>`. Schedules are strictly scoped to the verified caller session and cannot target another session.

### 8. Personal & Meeting Todos (Action Inbox / 个人待办与录音待办)
Create, list, update, complete, calibrate, or delete the user's personal todos AND meeting action items (`录音待办`) in Astrorder's Action Inbox (`待办`). Writes are silent (the UI list and badge refresh in real time without popping desktop notifications):

- List todos (pass `--include-meetings` or `--source all|meeting` to include/filter meeting action items with `source: "meeting"` & `meeting_id`):
  ```bash
  astrorder-agent todos list [--include-meetings] [--source personal|meeting|all] [--meeting-id <MEETING_ID>] [--status open|done|all] [--priority high|medium|low] [--owner "<NAME>"] [--project "<TAG>"] [--query "<KEYWORD>"]
  ```
- Create a personal todo silently (with optional session jump link, sidecar doc preview path, deduplicated due reminder + IM Bridge push, and recurrence):
  ```bash
  astrorder-agent todos create --text "周五前提交差旅报销" [--priority high|medium|low] [--due 2026-12-11] [--owner "<NAME>"] [--project "<TAG>"] [--note "<CONTEXT>"] [--linked-session "<AGENT::SESSION>"] [--source-path "<DOC_PATH>"] [--reminder-at "2026-12-11T09:30:00+08:00"] [--reminder-channel wechat|dingtalk|telegram|none] [--recurrence daily|weekdays|weekly:mon|weekly:fri|monthly:15]
  ```
- Update fields or mark done/reopened (works seamlessly on both personal todos and meeting action items by ID; marking a recurring item `done` automatically spawns the next cycle):
  ```bash
  astrorder-agent todos done --id <TODO_OR_ACTION_ID>
  astrorder-agent todos update --id <TODO_OR_ACTION_ID> [--text "<TEXT>"] [--status open|done] [--priority high|medium|low] [--owner "<NAME>"] [--due "<YYYY-MM-DD>"] [--note "<NOTE>"] [--linked-session "<KEY>"] [--source-path "<PATH>"] [--reminder-at "<RFC3339>"] [--recurrence "<RULE>"]
  ```
- Record one-click decision calibration feedback (`accepted` / `fix_in_execution` / `out_of_scope`) on a personal todo or meeting action item (persists in history, adjusts priority/status, and silently notifies the command-center or linked session unless `--no-notify` is set) or inspect feedback history:
  ```bash
  astrorder-agent todos feedback --id <TODO_OR_ACTION_ID> --decision accepted|fix_in_execution|out_of_scope [--reason "<NOTE>"] [--no-notify]
  astrorder-agent todos feedbacks [--todo-id <TODO_ID>] [--decision <DECISION>] [--limit 50]
  ```
- Delete a personal todo or meeting action item:
  ```bash
  astrorder-agent todos delete --id <TODO_OR_ACTION_ID>
  ```
Use `todos` for human action items in the user's inbox; use `schedules` when Astrorder should automatically wake up and prompt this Agent on a timer/cron.

### 8b. Recorded Meetings & Meeting Action Items (会议纪要与录音待办)
Inspect recorded meeting minutes and manage meeting action items directly via the `meetings` namespace (in addition to unified `todos --include-meetings`):

- List recorded meetings (returns `id`, `title`, `meeting_date`, `created_at`, `project_key`, `status`, `summary`, and open/total action item counts):
  ```bash
  astrorder-agent meetings list [--status all|open_actions|completed] [--project "<TAG>"] [--query "<KEYWORD>"] [--limit 50]
  ```
- Read a single meeting's full structured minutes, summary, topics, decisions, risks, transcript/segments, and all `action_items`:
  ```bash
  astrorder-agent meetings get --id <MEETING_ID> [--no-transcript]
  ```
- Manage meeting action items (`录音待办`) directly:
  ```bash
  astrorder-agent meetings action-items list [--meeting-id <MEETING_ID>] [--status open|done|all] [--owner "<NAME>"] [--priority high|medium|low] [--query "<KEYWORD>"]
  astrorder-agent meetings action-items update --id <ITEM_ID> [--meeting-id <MEETING_ID>] [--text "<TEXT>"] [--status open|done] [--priority high|medium|low] [--owner "<NAME>"] [--due "<YYYY-MM-DD>"] [--note "<NOTE>"] [--reminder-at "<RFC3339>"] [--recurrence "<RULE>"]
  astrorder-agent meetings action-items done --id <ITEM_ID> [--meeting-id <MEETING_ID>]
  astrorder-agent meetings action-items feedback --id <ITEM_ID> [--meeting-id <MEETING_ID>] --decision accepted|fix_in_execution|out_of_scope [--reason "<NOTE>"] [--no-notify]
  astrorder-agent meetings action-items delete --id <ITEM_ID> [--meeting-id <MEETING_ID>]
  ```

### 8c. Noosphere / 识海 (`mind.*` — Native Personal Digital Consciousness, Constellation, Mind Codex, Chronicle & L2 Knowledge Vault)
Operate Astrorder's native **Noosphere (`识海`)** directly as the single source of truth for both **L1 Cognitive Memory** (cross-realm identity, entity constellation, semantic relations, episodic Chronicle memories, Mind Codex principles, and Soul Proposals) and the **L2 Knowledge Vault** (reusable troubleshooting patterns, engineering experiences, technical guides, and project rules). Every Realm enforces strict isolation (e.g., `work`, `invest`, `life`).

- **On-Demand Hybrid Recall & L2 Knowledge Vault (`mind recall` / `mind learn` — Zero Automatic Injection into Normal Sessions)**:
  Normal coding sessions never receive automatic Noosphere injection. Before troubleshooting a recurring issue, checking historical decisions, or verifying project conventions, invoke `mind recall` **on demand**:
  1. Call `mind recall --query "<Q>"` first — it fuses Vector Semantics + SQLite FTS5 BM25 + 1~2 hop Graph Diffusion and returns compact **L0 summaries** with `verified_at` freshness dates (automatically scoped to the caller's Realm/project when `--realm`/`--project` are omitted, excluding `stale`/`superseded` items by default).
  2. Always inspect `verified_at` / `updated_at` freshness on returned hits, then drill into the full Markdown body ONLY when relevant via `mind knowledge get --id <ID>` (or `--topic <TOPIC>`).
  3. After solving a non-trivial bug, discovering a reusable pattern, or locking in a durable project rule, distill it into L2 using `mind learn --topic "<SHORT_KEY>" ...`. Re-using the same `--topic` updates in-place and refreshes `verified_at` to prevent duplicate sprawl. **NEVER** dump raw chat logs, full session transcripts, or one-off task chatter into L2.
  ```bash
  astrorder-agent mind recall --query "<Q>" [--realm work|invest|life] [--project "<PROJ>"] [--layer all|l1|l2] [--detail l0|l1|full] [--limit 8] [--include-stale]
  astrorder-agent mind learn --topic "<SHORT_KEY>" --title "<TITLE>" --summary "<L0_SUMMARY>" --body "<DISTILLED_MD>" [--body-file "<PATH>"] [--kind experience|pattern|guide|project_rule|reference] [--realm work|invest|life|universal] [--project "<PROJ>"] [--tags "a,b"] [--supersedes "<OLD_ID_OR_TOPIC>"]
  astrorder-agent mind knowledge list [--realm work] [--project "<PROJ>"] [--kind experience|pattern|guide|project_rule|reference] [--status active|stale|superseded|all] [--query "<KW>"] [--limit 50]
  astrorder-agent mind knowledge get (--id <KNOW_ID> | --topic "<TOPIC_KEY>")
  astrorder-agent mind knowledge status --id <KNOW_ID> [--status active|stale|superseded] [--verify]
  astrorder-agent mind knowledge delete --id <KNOW_ID>
  ```
- Inspect realms, identity, and entities (always pass `--realm <CURRENT_REALM>` inside a realm workspace — NEVER run unscoped `mind overview` across realms when checking schedules):
  ```bash
  astrorder-agent mind overview --realm work|invest|life
  astrorder-agent mind realms list
  astrorder-agent mind realms upsert --slug <SLUG> --name "<NAME>" [--subtitle "<SUB>"] [--accent cobalt|orange|teal|mustard|indigo|slate] [--isolation strict|shared] [--project-tags "公司"] [--project-names "stock"]
  astrorder-agent mind realms projects --realm <REALM>
  astrorder-agent mind realms migrate-session --realm <REALM> --agent-id <AGENT_ID> --session-id <SESSION_ID> [--replace-old-workspace "<OLD_WS>"] [--unbind-legacy-project] [--set-active] [--ensure-nightly]
  ```
- **Privacy-Safe Cross-Realm Schedule Conflict Check** (title + date/time only from peer Realms, Action Inbox todos, and meeting action items — zero sensitive bodies):
  ```bash
  astrorder-agent mind schedule --realm <CURRENT_REALM> [--days 14]
  astrorder-agent mind conflicts --realm <CURRENT_REALM> [--days 14]
  ```
- Set owner digital-self identity & voice fingerprint:
  ```bash
  astrorder-agent mind identity --name "<OWNER>" [--tagline "<ROLE>"] [--bio "<BIO>"] [--voice "<VOICE_STYLE>"] [--values "<V1,V2>"]
  ```
- Manage Constellation entities & semantic relations (use `entities get` for fast single-star inspection instead of dumping full `overview`; `entities upsert` shallow-merges `--attr` by default):
  ```bash
  astrorder-agent mind entities list [--realm work] [--kind person|org|project|system|asset|goal|concept|place|habit] [--query "<KW>"]
  astrorder-agent mind entities get --realm work (--id <ID> | --ref "<REF>" | --name "<NAME>")
  astrorder-agent mind entities upsert --realm work [--ref "sys:core-api"] --kind project --name "<NAME>" [--summary "<SUMMARY>"] [--status active|watch|blocked|done] [--importance 1-5] [--self] [--aliases "<A,B>"] [--tags "<T1,T2>"] [--project "<ASTRO_PROJ>"] [--linked-paths "<PATH>"] [--attr "k=v"] [--tone family|friend|advisor|familiar|team|leadership|vendor|peer]
  astrorder-agent mind entities delete --id <ENTITY_ID>
  astrorder-agent mind relations upsert --realm work --from "<ID_OR_REF_OR_NAME>" --to "<ID_OR_REF_OR_NAME>" --rel <PREDICATE> [--label "<ZH_LABEL>"] [--note "<NOTE>"] [--weight 1-5]
  astrorder-agent mind relations delete --id <REL_ID>
  ```
- Read, write, and delete Mind Codex principles and Chronicle memories (`mind capture` is an alias for `mind memories add`; use `--date YYYY-MM-DD --time-range "..." --time-blocking` for calendar/conflict-aware events, and `--supersedes <OLD_ID_OR_REF>` when correcting an outdated fact):
  ```bash
  astrorder-agent mind principles list [--realm work] [--category redline|heuristic|boundary|voice|value]
  astrorder-agent mind principles upsert --realm work|universal --category redline|heuristic|boundary|voice|value --title "<TITLE>" --statement "<RULE>" [--rationale "<WHY>"] [--confidence 0.92]
  astrorder-agent mind principles delete --id <PRIN_ID>
  astrorder-agent mind memories list [--realm work] [--kind decision|event|insight|commitment|preference|milestone|note] [--query "<KW>"] [--limit 50]
  astrorder-agent mind capture --realm work --kind decision --title "<TITLE>" --content "<BODY>" [--ref "mem:..."] [--entities "sys:core-api,person:alice"] [--supersedes "<OLD_ID_OR_REF>"] [--impact high|medium|low] [--date YYYY-MM-DD] [--time-range "09:30-11:30"] [--time-blocking] [--tags "<T1,T2>"] [--pinned]
  astrorder-agent mind memories delete --id <MEM_ID>
  ```
- **Bulk / Atomic Sync (`mind batch`)**: Migrate or sync multiple entities, relations, principles, and memories idempotently via `--file <JSON_PATH>` or `--stdin`:
  ```bash
  astrorder-agent mind batch --file "<MIGRATION_PAYLOAD.json>"
  ```
- Review proposals (single or batch), synthesize a section-budgeted Mind Capsule, log & calibrate formal decisions, publish briefings, calibrate tone with verbatim Voice Samples, manage loops & pre-flight packs, and run Graph-RAG / Pulse / Ghostwriting / Domino analysis:
  ```bash
  astrorder-agent mind proposals list [--realm work] [--status pending|accepted|dismissed|all]
  astrorder-agent mind proposals create --realm <REALM> --kind memory|relation|principle|entity|project_binding --title "<TITLE>" --summary "<SUMMARY>" [--confidence 0.85] [--dedupe-key "<KEY>"] [--memory-kind decision] [--impact high|medium|low] [--project-key "<ID>"] [--project-name "<NAME>"] [--workspace "<PATH>"] [--tag "<TAG>"] [--from-id "<ID>"] [--to-id "<ID>"] [--rel "<REL>"] [--label "<LABEL>"]
  astrorder-agent mind proposals resolve (--id <PROP_ID> | --ids "<ID1,ID2>" | --all-pending --realm work) --action accept|dismiss
  astrorder-agent mind capsule [--realm work] [--project "<PROJ>"] [--query "<TOPIC>"] [--max-chars 2200]
  astrorder-agent mind graphrag --query "<TOPIC>" [--realm work]
  astrorder-agent mind pulse --realm work (--id <ENTITY_ID> | --ref "<REF>" | --name "<NAME>")
  astrorder-agent mind domino --realm work (--id <ENTITY_ID> | --ref "<REF>" | --name "<NAME>") [--scenario "<SCENARIO>"]
  astrorder-agent mind decisions list [--realm work] [--status pending|due|calibrated]
  astrorder-agent mind decisions log --realm work --title "<TITLE>" --verdict "<VERDICT>" [--review-days 14]
  astrorder-agent mind decisions calibrate --id <DEC_ID> --outcome accurate|partial|regret [--lesson "<LESSON>"]
  astrorder-agent mind style sample-add --realm work --target "<NAME>" --role family|friend|advisor|familiar|team|leadership|vendor|peer --text "<VERBATIM_OWNER_MSG>"
  astrorder-agent mind ghostwrite --realm work --target "<NAME>" --intent "<INTENT>" [--role auto|family|friend|advisor|familiar|team|leadership|vendor|peer] [--allow-external-llm]
  astrorder-agent mind loops [--realm work]
  astrorder-agent mind loops resolve --id <LOOP_ID> --action close|delegate|restore|snooze|draft_nudge
  astrorder-agent mind briefing publish --realm work --kind morning|evening|pre_meeting --title "<TITLE>" --summary "<BODY>" [--action-item "<ACT>"]
  astrorder-agent mind preflight [--realm work] [--status pending]
  astrorder-agent mind preflight resolve --id <PACK_ID> --action approve|reject|dismiss [--note "<NOTE>"]
  astrorder-agent mind preflight reconcile --realm work --active "<ACTIVE_TITLE_1,ACTIVE_TITLE_2>"
  astrorder-agent mind assimilate [--realm work] [--since 7d] [--auto-commit]
  astrorder-agent mind mirror --prompt "<DILEMMA_OR_MESSAGE>" [--realm work] [--mode local|llm] [--save] [--allow-external-llm]
  ```

### 9. Bots (Workspace-Backed Domain Bots)
Discover and invoke registered Bots (each Bot owns its dedicated workspace, `AGENTS.md`, and `.agents/skills/`):
- List registered Bots:
  ```bash
  astrorder-agent bots list
  ```
- Invoke a Bot (spawns a clean new job session in the Bot's workspace and optionally copies caller files into the Bot's `inbox/<job-id>/`):
  ```bash
  astrorder-agent bots invoke --bot <BOT_SLUG_OR_NAME> --operation-id <UNIQUE_OP_ID> --title "<JOB_TITLE>" --prompt "<SELF_CONTAINED_BRIEF>" [--attach "<PATH1>,<PATH2>"]
  ```
Give the Bot a concise, self-contained brief and attach key reference files when helpful so it does not have to crawl external projects by default; Astrorder also includes optional caller context pointers so the Bot can still inspect or ask back if it decides more detail is needed. Follow up with `astrorder-agent sessions read --key <BOT_JOB_SESSION_KEY>` until the Bot finishes.

### 10. Extensions & Third-Party Plugins (`ext.*`)
Astrorder hosts built-in and third-party plugins (such as CI/CD tools, issue trackers, or internal integrations) without hardcoding vendor commands into core skills. Discover enabled plugin capabilities first, then invoke them with caller workspace context automatically attached:

- List all capabilities exposed by currently enabled plugins (includes `plugin_id`, `capability_id`, `summary`, and `input_schema`):
  ```bash
  astrorder-agent ext list
  ```
- Invoke any enabled plugin capability:
  ```bash
  astrorder-agent ext call <PLUGIN_ID> <CAPABILITY_ID> [--param key=value ...] [--json '<JSON_OBJECT>']
  ```
When a plugin provides its own skill (e.g. `astrorder-gitlab-ci`), load that skill for plugin-specific workflows and parameter details.

### 11. Learning Radar (Bot-Driven Blind-Spot Discovery & Mastery)
Interact with Astrorder Learning Radar (`成长雷达`) to inspect active blind spots, ingest Mentor Bot scan results, or archive mastered topics after a study session:

- View pending blind spots and due spaced-repetition reviews:
  ```bash
  astrorder-agent learning status [--status open|learning|review_due|mastered]
  ```
- Submit structured scan results from the Mentor Bot:
  ```bash
  astrorder-agent learning ingest --run-id <RUN_ID> --file <RESULT.json>
  ```
- Mark a topic mastered / save takeaways & local Markdown note path:
  ```bash
  astrorder-agent learning update --topic-id <TOPIC_ID> --status mastered --notes "<SUMMARY>" --notes-file "<NOTE_PATH>"
  ```
- Trigger a manual Mentor Bot scan:
  ```bash
  astrorder-agent learning scan [--days 7]
  ```

### 12. Other Capabilities via the Same CLI
Blackboard, swarm coordination, workspace discovery and the monitor room are separate skills, but every one of them calls this same executable with a UTF-8 JSON file:

```bash
astrorder-agent invoke <capability> --input-file "<PATH_TO_INPUT.json>"
```

Use `astrorder-agent catalog` to discover capability ids and their fields. Do not switch to MCP or an inline shell-quoted payload. Load the matching sibling skill (`astrorder-blackboard`, `astrorder-swarm`, `astrorder-workspace`, `astrorder-monitor`, `astrorder-browser`) for its command details.
