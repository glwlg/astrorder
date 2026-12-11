---
name: astrorder-meetings
display_name: 会议纪要与录音待办
description: Use when inspecting recorded meeting minutes, transcripts, decisions, or managing meeting action items (录音待办) via `aoa meetings`.
---

# Astrorder Recorded Meetings & Action Items (`aoa meetings`)

Inspect recorded meeting minutes and manage meeting action items (`录音待办`) directly via `aoa meetings`.

## Executable Location & Caller Identity

Use this installed skill's verified sibling executable: `<skill_dir>/scripts/aoa.exe` on Windows or `<skill_dir>/scripts/aoa` on Unix. Resolve `<skill_dir>` from the Agent's skill loader, never from cwd or an assumed PATH. In commands below, `aoa` means that exact executable.

Caller identity binding (`agent_id`, `connection_id`, `profile_name`, `runtime`) is resolved by the runtime:
- **Hermes**: Automatically discovers `<home>/astrorder-caller.json` and uses `HERMES_SESSION_ID`.
- **Codex**: Uses `CODEX_THREAD_ID` and resolves caller binding via `ASTRORDER_CALLER_CONFIG`.
  - Bash: `export ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH}}"`
  - PowerShell: `$env:ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH_WIN}}"`
- **Grok**: Uses runtime-provided `GROK_SESSION_ID` and caller binding via `ASTRORDER_CALLER_CONFIG`.
  - Bash: `export ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH}}"`
  - PowerShell: `$env:ASTRORDER_CALLER_CONFIG="{{CALLER_CONFIG_PATH_WIN}}"`
- **Antigravity**: Uses `ANTIGRAVITY_CONVERSATION_ID` and resolves caller binding automatically via sibling `astrorder-caller.json`.

## Commands

- List recorded meetings (returns `id`, `title`, `meeting_date`, `created_at`, `project_key`, `status`, `summary`, and open/total action item counts):
  ```bash
  aoa meetings list [--status all|open_actions|completed] [--project "<TAG>"] [--query "<KEYWORD>"] [--limit 50]
  ```
- Read a single meeting's full structured minutes, summary, topics, decisions, risks, transcript/segments, and all `action_items`:
  ```bash
  aoa meetings get --id <MEETING_ID> [--no-transcript]
  ```
- Manage meeting action items (`录音待办`) directly (also unified under `aoa todos list --include-meetings`):
  ```bash
  aoa meetings action-items list [--meeting-id <MEETING_ID>] [--status open|done|all] [--owner "<NAME>"] [--priority high|medium|low] [--query "<KEYWORD>"]
  aoa meetings action-items update --id <ITEM_ID> [--meeting-id <MEETING_ID>] [--text "<TEXT>"] [--status open|done] [--priority high|medium|low] [--owner "<NAME>"] [--due "<YYYY-MM-DD>"] [--note "<NOTE>"] [--reminder-at "<RFC3339>"] [--recurrence "<RULE>"]
  aoa meetings action-items done --id <ITEM_ID> [--meeting-id <MEETING_ID>]
  aoa meetings action-items feedback --id <ITEM_ID> [--meeting-id <MEETING_ID>] --decision accepted|fix_in_execution|out_of_scope [--reason "<NOTE>"] [--no-notify]
  aoa meetings action-items delete --id <ITEM_ID> [--meeting-id <MEETING_ID>]
  ```
