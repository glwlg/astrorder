---
name: astrorder-gitlab-ci
description: Use when checking GitLab CI/CD pipeline status, stage/job progress, watching running pipelines until completion with auto-wakeup & failed log fetch, or reading failed CI job logs for the current workspace repository via Astrorder.
---

# Astrorder GitLab CI Plugin

Inspect self-hosted or cloud GitLab CI/CD pipelines, stage/job breakdowns, and ANSI-cleaned failure logs directly through Astrorder without managing personal access tokens or manual curl requests.

Astrorder automatically resolves the matching configured GitLab instance, repository path, branch, and HEAD commit from the calling session's workspace `.git/config` and `HEAD`.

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

## Commands

### 1. Inspect Latest Pipeline Stages & Jobs (Default for Current HEAD/Branch)
```bash
aoa ext call gitlab-ci-viewer pipeline
# Or specify a pipeline ID / branch:
aoa ext call gitlab-ci-viewer pipeline --param pipeline_id=12345
aoa ext call gitlab-ci-viewer pipeline --param ref=main
```

### 2. List Recent CI Pipelines
```bash
aoa ext call gitlab-ci-viewer pipelines --param limit=10
aoa ext call gitlab-ci-viewer pipelines --param ref=main --param limit=5
```

### 3. Read Failed or Running Job Logs (ANSI-Cleaned Tail)
```bash
aoa ext call gitlab-ci-viewer job_log --param job_id=67890 --param tail=200
```

### 4. Watch Running Pipeline Until Completion (Auto-Wake & Failed Log Fetch)
After `git push`, call `watch_pipeline` once instead of setting manual `schedule` polling timers. Astrorder polls the pipeline in the background (15s interval, 45m cap) and automatically wakes this session when it finishes — attaching the scrubbed last 80 lines of up to 3 failed jobs on failure.
```bash
# Watch latest running/pending pipeline on the current branch (default: notify on success + auto-fetch failed logs):
aoa ext call gitlab-ci-viewer watch_pipeline

# Watch a specific pipeline ID, or only wake on failure:
aoa ext call gitlab-ci-viewer watch_pipeline --param pipeline_id=12345
aoa ext call gitlab-ci-viewer watch_pipeline --param pipeline_id=12345 --param notify_on_success=false

# List active watches or cancel a watch:
aoa ext call gitlab-ci-viewer list_watches
aoa ext call gitlab-ci-viewer unwatch_pipeline --param watch_id=<WATCH_ID>
aoa ext call gitlab-ci-viewer unwatch_pipeline --param pipeline_id=12345
```

### Shortcut Alias
The equivalent shortcut subcommands remain supported for query commands (`watch_pipeline`, `list_watches`, and `unwatch_pipeline` use `aoa ext call gitlab-ci-viewer ...` above):
```bash
aoa gitlab status [--pipeline-id <ID>] [--ref <BRANCH>]
aoa gitlab pipelines [--ref <BRANCH>] [--limit 10]
aoa gitlab log --job-id <JOB_ID> [--tail 200]
```

Optional overrides for any command: `--param project=<GROUP/REPO>`, `--param instance_id=<INSTANCE_ID_OR_NAME>`, `--param workspace=<WORKSPACE_PATH>`.
