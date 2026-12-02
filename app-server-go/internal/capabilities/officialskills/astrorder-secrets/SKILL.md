---
name: astrorder-secrets
description: Use when a Specialist Bot needs zero-exposure API credentials or scoped execution via Astrorder Secret Vault.
---

# Astrorder Secret Vault & Zero-Exposure Broker

Use this skill whenever your Specialist Bot needs third-party API credentials configured in Astrorder Secret Management. Never ask the user to paste plaintext secrets into chat or write them into workspace files.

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

Access is strictly scoped to secrets bound to your Specialist Bot's workspace.

## 1. Discover Authorized Secrets

```bash
astrorder-agent secrets list
```

Returns authorized `alias`, `fields` (names, non-sensitive public values, and `{{secret:<field>}}` placeholders), `allowed_hosts`, `supports_token_broker`, and `security_level`. Never returns sensitive plaintext.

## 2. L1 Zero-Exposure HTTP Proxy (Platform-Agnostic Default)

Send requests to any allowlisted HTTPS API using `{{secret:<field>}}` placeholders in URL, headers, query, or body; Astrorder substitutes secrets in memory and redacts any echoed secret in responses:

```bash
# Generic REST API with placeholder or automatic Bearer injection
astrorder-agent secrets http --alias my_api --method POST \
  --url "https://api.example.com/v1/resource" \
  --auth bearer \
  --header "Content-Type: application/json" \
  --body-file payload.json

# Using a secret that has a declarative token_exchange rule (--auth token)
astrorder-agent secrets http --alias my_app --method POST \
  --url "https://api.example.com/v1/items" \
  --auth token \
  --header "Content-Type: application/json" \
  --body-file payload.json

# Multipart file upload through zero-exposure proxy
astrorder-agent secrets http --alias my_app --method POST \
  --url "https://api.example.com/v1/upload" \
  --auth token \
  --multipart-file "file=@asset.jpg"
```

## 3. L1 Short-Lived Token Broker & Local SDK Reverse Proxy Gateway

For official SDKs:

```bash
# Option A: If the secret defines a declarative token_exchange rule, fetch the cached short-lived token
astrorder-agent secrets token --alias my_app

# Option B: Mint an ephemeral local reverse proxy base URL for SDKs supporting custom base_url
astrorder-agent secrets gateway-url --alias my_app [--auth token|bearer|none]
```

Point the SDK's base URL to the returned `gateway_url` and pass `{{secret:<field>}}` placeholders where needed.

## 4. L2 Scoped Child-Process Execution (Opt-in Only)

Only when an official SDK requires local HMAC/RSA signing or hardcoded endpoints and the user explicitly enabled **L2 受控子进程环境变量注入** on this Specialist Bot's secret binding:

```bash
astrorder-agent secrets exec --alias my_app -- python run_sdk.py
```

Secrets are injected strictly into that child process (never into the Agent's own environment), and stdout/stderr are scrubbed in real time.

## Rules

- Always start with `astrorder-agent secrets list` to verify available aliases, field placeholders, and modes.
- Prefer L1 (`secrets http`, `secrets token`, `secrets gateway-url`) over L2 (`secrets exec`).
- Never print, log, or write secret values or short-lived tokens to workspace files or chat replies.
