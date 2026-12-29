---
name: astrorder-noosphere
display_name: 识海（长期记忆与知识库）
description: Use when recalling or writing Noosphere (识海) L1 cognitive memory (realms, entities, relations, principles, chronicle events, decisions, briefings, proposals, schedule conflicts) or L2 knowledge vault via `aoa mind`.
---

# Astrorder Noosphere / 识海 (`aoa mind`)

Operate Astrorder's native **Noosphere (`识海`)** as the single source of truth for **L1 Cognitive Memory** (identity, entity constellation, semantic relations, episodic Chronicle memories, Mind Codex principles, Soul Proposals) and **L2 Knowledge Vault** (reusable troubleshooting patterns, engineering experiences, technical guides, and project rules). Every Realm enforces strict isolation (`work`, `invest`, `life`).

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

**Sandbox note**: If a sandboxed terminal returns `Missing Astrorder agent token` or blocks localhost access, retry outside the sandbox (`BypassSandbox: true`).

## 1. On-Demand Hybrid Recall & L2 Knowledge Vault (`mind recall` / `mind learn`)

Normal coding sessions never receive automatic Noosphere injection. Invoke `mind recall` **on demand** before troubleshooting recurring issues, checking historical decisions, or verifying project conventions:
1. Call `mind recall --query "<Q>"` first — fuses Vector Semantics + SQLite FTS5 BM25 + 1–2 hop Graph Diffusion and returns compact **L0 summaries** with `verified_at` freshness dates (automatically scoped to the caller's Realm/project when omitted, excluding `stale`/`superseded` by default).
2. Inspect `verified_at` / `updated_at`, then drill into full Markdown ONLY when relevant via `mind knowledge get --id <ID>` (or `--topic <TOPIC>`).
3. After solving a non-trivial bug, discovering a reusable pattern, or locking in a durable project rule, distill it into L2 with `mind learn --topic "<SHORT_KEY>"`. Re-using `--topic` updates in-place and refreshes `verified_at`. **NEVER** dump raw chat logs or one-off task chatter into L2.

```bash
aoa mind recall --query "<Q>" [--realm work|invest|life] [--project "<PROJ>"] [--layer all|l1|l2] [--detail l0|l1|full] [--limit 8] [--include-stale]
aoa mind learn --topic "<SHORT_KEY>" --title "<TITLE>" --summary "<L0_SUMMARY>" --body "<DISTILLED_MD>" [--body-file "<PATH>"] [--kind experience|pattern|guide|project_rule|reference] [--realm work|invest|life|universal] [--project "<PROJ>"] [--tags "a,b"] [--supersedes "<OLD_ID_OR_TOPIC>"]
aoa mind knowledge list [--realm work] [--project "<PROJ>"] [--kind experience|pattern|guide|project_rule|reference] [--status active|stale|superseded|all] [--query "<KW>"] [--limit 50]
aoa mind knowledge get (--id <KNOW_ID> | --topic "<TOPIC_KEY>")
aoa mind knowledge status --id <KNOW_ID> [--status active|stale|superseded] [--verify]
aoa mind knowledge delete --id <KNOW_ID>
```

## 2. Realms, Identity & Privacy-Safe Schedule Conflicts

Always pass `--realm <CURRENT_REALM>` inside a realm workspace — **NEVER** run unscoped `mind overview` across sensitive realms when checking schedules.

```bash
aoa mind overview --realm work|invest|life
aoa mind realms list
aoa mind realms upsert --slug <SLUG> --name "<NAME>" [--subtitle "<SUB>"] [--accent cobalt|orange|teal|mustard|indigo|slate] [--isolation strict|shared] [--project-tags "公司"] [--project-names "stock"]
aoa mind realms projects --realm <REALM>
aoa mind realms migrate-session --realm <REALM> --agent-id <AGENT_ID> --session-id <SESSION_ID> [--replace-old-workspace "<OLD_WS>"] [--unbind-legacy-project] [--set-active] [--ensure-nightly]
aoa mind identity --name "<OWNER>" [--tagline "<ROLE>"] [--bio "<BIO>"] [--voice "<VOICE_STYLE>"] [--values "<V1,V2>"]

# Privacy-safe cross-realm schedule & conflict check (title + date/time only, zero sensitive bodies)
aoa mind schedule --realm <CURRENT_REALM> [--days 14]
aoa mind conflicts --realm <CURRENT_REALM> [--days 14]
```

## 3. Constellation Entities, Relations, Principles & Chronicle

Use `entities get` for fast single-star inspection (`entities upsert` shallow-merges `--attr`). Use `--date YYYY-MM-DD --time-range "..." --time-blocking` for calendar-aware events and `--supersedes <OLD_ID_OR_REF>` when correcting an outdated fact.

```bash
aoa mind entities list [--realm work] [--kind person|org|project|system|asset|goal|concept|place|habit] [--query "<KW>"]
aoa mind entities get --realm work (--id <ID> | --ref "<REF>" | --name "<NAME>")
aoa mind entities upsert --realm work [--ref "sys:core-api"] --kind project --name "<NAME>" [--summary "<SUMMARY>"] [--status active|watch|blocked|done] [--importance 1-5] [--self] [--aliases "<A,B>"] [--tags "<T1,T2>"] [--project "<ASTRO_PROJ>"] [--linked-paths "<PATH>"] [--attr "k=v"] [--tone family|friend|advisor|familiar|team|leadership|vendor|peer]
aoa mind entities delete --id <ENTITY_ID>
aoa mind relations upsert --realm work --from "<ID_OR_REF_OR_NAME>" --to "<ID_OR_REF_OR_NAME>" --rel <PREDICATE> [--label "<ZH_LABEL>"] [--note "<NOTE>"] [--weight 1-5]
aoa mind relations delete --id <REL_ID>

aoa mind principles list [--realm work] [--category redline|heuristic|boundary|voice|value]
aoa mind principles upsert --realm work|universal --category redline|heuristic|boundary|voice|value --title "<TITLE>" --statement "<RULE>" [--rationale "<WHY>"] [--confidence 0.92]
aoa mind principles delete --id <PRIN_ID>

aoa mind memories list [--realm work] [--kind decision|event|insight|commitment|preference|milestone|note] [--query "<KW>"] [--limit 50]
aoa mind capture --realm work --kind decision --title "<TITLE>" --content "<BODY>" [--ref "mem:..."] [--entities "sys:core-api,person:alice"] [--supersedes "<OLD_ID_OR_REF>"] [--impact high|medium|low] [--date YYYY-MM-DD] [--time-range "09:30-11:30"] [--time-blocking] [--tags "<T1,T2>"] [--pinned]
aoa mind memories delete --id <MEM_ID>
aoa mind batch --file "<MIGRATION_PAYLOAD.json>"
```

## 4. Proposals, Capsules, Decisions, Loops, Briefings & Analysis

```bash
aoa mind proposals list [--realm work] [--status pending|accepted|dismissed|all]
aoa mind proposals create --realm <REALM> --kind memory|relation|principle|entity|project_binding --title "<TITLE>" --summary "<SUMMARY>" [--confidence 0.85] [--dedupe-key "<KEY>"] [--memory-kind decision] [--impact high|medium|low] [--project-key "<ID>"] [--project-name "<NAME>"] [--workspace "<PATH>"] [--tag "<TAG>"] [--from-id "<ID>"] [--to-id "<ID>"] [--rel "<REL>"] [--label "<LABEL>"]
aoa mind proposals resolve (--id <PROP_ID> | --ids "<ID1,ID2>" | --all-pending --realm work) --action accept|dismiss
aoa mind capsule [--realm work] [--project "<PROJ>"] [--query "<TOPIC>"] [--max-chars 2200]
aoa mind graphrag --query "<TOPIC>" [--realm work]
aoa mind pulse --realm work (--id <ENTITY_ID> | --ref "<REF>" | --name "<NAME>")
aoa mind domino --realm work (--id <ENTITY_ID> | --ref "<REF>" | --name "<NAME>") [--scenario "<SCENARIO>"]
aoa mind decisions list [--realm work] [--status pending|due|calibrated]
aoa mind decisions log --realm work --title "<TITLE>" --verdict "<VERDICT>" [--review-days 14]
aoa mind decisions calibrate --id <DEC_ID> --outcome accurate|partial|regret [--lesson "<LESSON>"]
aoa mind style sample-add --realm work --target "<NAME>" --role family|friend|advisor|familiar|team|leadership|vendor|peer --text "<VERBATIM_OWNER_MSG>"
aoa mind ghostwrite --realm work --target "<NAME>" --intent "<INTENT>" [--role auto|family|friend|advisor|familiar|team|leadership|vendor|peer] [--allow-external-llm]
aoa mind loops [--realm work]
aoa mind loops resolve --id <LOOP_ID> --action close|delegate|restore|snooze|draft_nudge
aoa mind briefing publish --realm work --kind morning|evening|pre_meeting --title "<TITLE>" --summary "<BODY>" [--action-item "<ACT>"]
aoa mind preflight [--realm work] [--status pending]
aoa mind preflight resolve --id <PACK_ID> (--action approve|reject|dismiss | --option-id <OPT_ID>) [--user-input "<TEXT>"] [--field "<KEY>=<VAL>"] [--form-values '{"<KEY>":"<VAL>"}'] [--note "<NOTE>"]
aoa mind preflight reconcile --realm work --active "<ACTIVE_TITLE_1,ACTIVE_TITLE_2>"
aoa mind assimilate [--realm work] [--since 7d] [--auto-commit]
aoa mind mirror --prompt "<DILEMMA_OR_MESSAGE>" [--realm work] [--mode local|llm] [--save] [--allow-external-llm]
```
