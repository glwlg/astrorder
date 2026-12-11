---
name: astrorder-learning-radar
display_name: 成长雷达（主动学习与复盘）
description: Use when checking Learning Radar (成长雷达) blind spots, spaced-repetition reviews, ingesting Mentor Bot scan results, or archiving mastered study topics via `aoa learning`.
---

# Astrorder Learning Radar (`aoa learning`)

Interact with Astrorder Learning Radar (`成长雷达`) to inspect active blind spots, submit Mentor Bot scan results, or archive mastered topics after a study session.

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

- View pending blind spots and due spaced-repetition reviews:
  ```bash
  aoa learning status [--status open|learning|review_due|mastered]
  ```
- Submit structured scan results from the Mentor Bot:
  ```bash
  aoa learning ingest --run-id <RUN_ID> --file <RESULT.json>
  ```
- Mark a topic mastered / save takeaways & local Markdown note path:
  ```bash
  aoa learning update --topic-id <TOPIC_ID> --status mastered --notes "<SUMMARY>" --notes-file "<NOTE_PATH>"
  ```
- Trigger a manual Mentor Bot scan:
  ```bash
  aoa learning scan [--days 7]
  ```
