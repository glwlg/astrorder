---
name: astrorder-colab-compute
description: Use when the user wants to use Google Colab GPUs (Google AI Ultra 2000 Compute Units) to run MiniMax H3 video generation, small-model inference/LoRA fine-tuning, Python scripts, queue for scarce GPUs (G4 96GB / H100 / A100 / L4) with anti-abuse backoff, pull generated artifacts (.mp4/weights) back to the workspace, or release GPUs to save Compute Units.
---

# Astrorder Google Colab Compute Plugin (`colab-compute`)

Control the user's Google Colab Compute Units (e.g., Google AI Ultra 20x — 2,000 CU/month) directly through Astrorder without requiring the user to touch CLI flags, GCP consoles, or browser notebooks.

## Executable Location

Use this installed skill's verified sibling executable: `<skill_dir>/scripts/astrorder-agent.exe` on Windows or `<skill_dir>/scripts/astrorder-agent` on Unix. In commands below, `astrorder-agent` means that exact executable.

## Golden Rules (Cost & Anti-Abuse Guardrails)

1. **Always inspect status first**: Run `colab status` before allocating a new GPU so you reuse an existing live GPU instead of spawning duplicate instances or hitting the concurrent session cap (HTTP 412).
2. **Pick the right GPU for the workload**:
   - **MiniMax H3 / large video generation / >40GB VRAM models**: prioritize `G4,H100,A100` (`G4` is RTX PRO 6000 Blackwell 96GB at ~9.6 CU/h — best VRAM/CU value).
   - **Small models (<=14B inference, LoRA fine-tuning, Whisper, ComfyUI small workflows)**: prioritize `L4,A100,T4` (`L4` 24GB is ~2.0 CU/h and widely available).
3. **Never write manual busy-wait retry loops**: Use `queue_job` once. Astrorder's built-in scheduler handles exponential backoff + jitter, priority fallback, off-peak scheduling, and **automatically wakes this session** once a GPU is acquired or the script finishes.
4. **Never auto-release GPUs by default (`relay_protected=true`, `auto_stop_on_complete=false`)**:
   - Scarce GPUs (G4 / H100 / A100) are shared across multiple Bots via relay handoff and kept alive by Astrorder's 3-layer keep-alive.
   - **By default, DO NOT call `colab stop` when finishing a task**, and do NOT write "完成后自动释放 GPU" into `queue_job` prompts — simply pull your output artifacts back to the workspace and report completion (including the live GPU `endpoint`) so the user can hand it to the next Bot or release manually.
   - Only pass `auto_stop_on_complete=true` or call `colab stop` when the user **explicitly** instructs you in this conversation to release the GPU immediately upon completion.
5. **Persist ALL models in Google Drive (never re-download!)**:
   - Every `queue_job` has `mount_drive=true` by default. Once a GPU is allocated, Astrorder **automatically mounts Google Drive** at `/content/drive` via Colab's official `dfs_ephemeral` credentials propagation and symlinks/exports:
     - `ASTRORDER_MODEL_CACHE` & `/content/models` → `/content/drive/MyDrive/astrorder-models`
     - `HF_HOME` / `HUGGINGFACE_HUB_CACHE` / `TRANSFORMERS_CACHE` / `DIFFUSERS_CACHE` → `.../hf`
     - `TORCH_HOME` → `.../torch`
     - `MODELSCOPE_CACHE` → `.../modelscope`
     - `MINIMAX_H3_CACHE` → `.../minimax-h3`
   - **Subprocess tip**: When running `!shell` commands, source `/tmp/astrorder_drive_env.sh` (`!source /tmp/astrorder_drive_env.sh && python ...`) so every child process inherits all Drive cache env vars.
   - **Performance tip**: Google Drive FUSE excels at avoiding 30GB+ internet re-downloads (especially on Google One Ultra 30TB Drive). If a model has thousands of tiny files or needs faster random reads during inference, copy from `/content/models/<model>` to local NVMe `/tmp/<model>` once at startup — never re-download from HuggingFace/internet when cached on Drive!
   - **First-time Drive consent**: Only on the very first Drive mount for a Google account, Colab returns a one-time consent URL (`drive_auth_url`). Surface that link to the user; once they approve and click continue (`confirm_drive_auth`), every future GPU session mounts Google Drive silently and automatically.

## Commands

### 1. Check Account, Compute Unit Balance, Active GPUs & Queue
```bash
astrorder-agent ext call colab-compute status --param refresh=true
```

### 1b. Pre-Authorize or Manually Mount Google Drive & Setup Persistent Model Cache
```bash
# Recommended after binding or switching Google accounts (reuses idle runtime without stopping it,
# or allocates a low-cost temporary CPU runtime, surfaces consent URL if needed, and auto-releases it):
astrorder-agent ext call colab-compute preauth_drive

# Manually mount on a specific active runtime:
astrorder-agent ext call colab-compute mount_drive --param endpoint="<ENDPOINT>"
# If first-time browser Drive consent was approved by the user:
astrorder-agent ext call colab-compute confirm_drive_auth --param endpoint="<ENDPOINT>"
```

### 2. Queue GPU Acquisition (Agent-Managed or One-Shot Auto-Stop Script)
```bash
# Option A: Script mode (acquire -> run -> pull .mp4 -> keep GPU alive by default -> wake session)
astrorder-agent ext call colab-compute queue_job \
  --param title="MiniMax H3 10s 产品开场视频" \
  --param template=minimax_h3 \
  --param gpu_priority="G4,H100,A100" \
  --param high_mem=true \
  --param auto_stop_on_complete=false \
  --param relay_protected=true \
  --param output_dir="output" \
  --param artifact_paths="/content/h3_output.mp4" \
  --param script="<python_script>"

# Option B: Agent-managed mode (acquire GPU in background, keep alive with 0 idle timeout, wake this session once ready)
astrorder-agent ext call colab-compute queue_job \
  --param title="抢占 G4 交互式模型调试" \
  --param mode=agent_managed \
  --param gpu_priority="G4,A100,L4" \
  --param idle_release_minutes=0 \
  --param auto_stop_on_complete=false \
  --param relay_protected=true

# Option C: Specialist Bot handoff (acquire GPU + mount Drive, then automatically dispatch to a specialist Bot with full prompt)
astrorder-agent ext call colab-compute queue_job \
  --param title="MiniMax H3 宣传片渲染" \
  --param mode=agent_managed \
  --param target_bot_id="video" \
  --param prompt="使用 MiniMax H3 生成 10s 1080p 宣传片片段并输出到工作区 output 目录" \
  --param gpu_priority="G4,H100,A100"

# Option D: Adjust an already queued job in place (extend wait / set 0 for infinite wait / update GPU fallback chain / probe immediately)
astrorder-agent ext call colab-compute update_job \
  --param job_id="<JOB_ID>" \
  --param max_wait_minutes=0 \
  --param gpu_priority="G4,A100" \
  --param probe_now=true
```

### 3. Execute Python / Shell Commands on an Active GPU (and Kernel Recovery)
```bash
# Prefix shell commands with ! (standard IPython syntax)
astrorder-agent ext call colab-compute exec --param endpoint="<ENDPOINT>" --param code="!nvidia-smi"

# For long-running weight downloads (HuggingFace/GitHub -> Google Drive, 100% cloud-direct, zero local traffic)
# or multi-minute video generation, launch in background and poll logs/GPU instead of blocking one exec call:
astrorder-agent ext call colab-compute exec --param endpoint="<ENDPOINT>" --param code="!nohup bash -lc 'source /tmp/astrorder_drive_env.sh && python3 /content/run.py' > /tmp/run.log 2>&1 & echo PID=\$!"
astrorder-agent ext call colab-compute exec --param endpoint="<ENDPOINT>" --param code="!ps -ef | grep run.py; tail -n 30 /tmp/run.log"

# If a remote Jupyter kernel ever gets stuck/busy or holds old VRAM, reset it without releasing the GPU VM:
astrorder-agent ext call colab-compute restart_kernel --param endpoint="<ENDPOINT>" --param mode=restart
```

### 3b. Multi-Bot GPU Relay (Hand Off Live GPU to Another Bot / Toggle Stop Protection)
```bash
# Hand off an already-running GPU to another specialist Bot (restarts remote kernel to clear VRAM, keeps Drive cache, enables stop protection):
astrorder-agent ext call colab-compute handoff \
  --param endpoint="<ENDPOINT>" \
  --param target_bot_id="video" \
  --param title="第二棒：视频生成" \
  --param prompt="复用当前在线 G4 与 Drive 模型库完成渲染并输出到 ./output" \
  --param reset_kernel=true \
  --param keep_gpu_alive=true

# Toggle multi-Bot relay stop protection on a live GPU:
astrorder-agent ext call colab-compute relay_protect --param endpoint="<ENDPOINT>" --param protected=true
```

### 4. Upload Input Files & Pull Generated Videos / Weights Back to Workspace
```bash
astrorder-agent ext call colab-compute upload --param endpoint="<ENDPOINT>" --param local_path="scripts/run_h3.py" --param remote_path="/content/run_h3.py"
astrorder-agent ext call colab-compute download --param endpoint="<ENDPOINT>" --param remote_path="/content/h3_output.mp4" --param output_dir="output"
```

### 5. Inspect Queue Job / Cancel / Release GPU Immediately
```bash
astrorder-agent ext call colab-compute job_status --param job_id="<JOB_ID>"
astrorder-agent ext call colab-compute cancel_job --param job_id="<JOB_ID>" --param release_runtime=true
astrorder-agent ext call colab-compute stop --param endpoint="<ENDPOINT>"
# Emergency stop all active GPUs:
astrorder-agent ext call colab-compute stop --param all=true
```
