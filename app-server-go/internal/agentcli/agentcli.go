// Package agentcli implements the public astrorder-agent command as a thin,
// single-attempt HTTP client. Run is reusable by a future astrorderctl adapter.
package agentcli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"astrorder.dev/app-server/internal/envstore"
)

const (
	programName           = "aoa"
	defaultBaseURL        = "http://127.0.0.1:30001"
	invokePath            = "/api/v1/agent/invoke"
	defaultRequestTimeout    = 60 * time.Second
	browserRequestTimeout    = 30 * time.Minute
	colabRequestTimeout      = 15 * time.Minute
	webSentinelScrapeTimeout = 15 * time.Minute
	maxPayloadRequestTimeout = 35 * time.Minute
	defaultMaxBodyBytes   = int64(16_000_000)
	defaultMaxErrorBytes  = int64(64 << 10)
)

// EnvLookup matches os.LookupEnv and makes command configuration injectable.
type EnvLookup func(string) (string, bool)

// Config contains bounded transport and filesystem dependencies for tests and
// embedding. Zero values select the production defaults.
type Config struct {
	HTTPClient        *http.Client
	ReadFile          func(string) ([]byte, error)
	OpenEnvironment   func(string) (map[string]string, error)
	Executable        func() (string, error)
	RequestTimeout    time.Duration
	MaxBodyBytes      int64
	MaxErrorBodyBytes int64
}

// OptionRegistration describes one positional or named command option.
type OptionRegistration struct {
	Name       string   `json:"name"`
	Flags      []string `json:"flags,omitempty"`
	Metavar    string   `json:"metavar,omitempty"`
	Type       string   `json:"type"`
	Positional bool     `json:"positional"`
	Required   bool     `json:"required"`
	HasDefault bool     `json:"has_default"`
	Default    any      `json:"default,omitempty"`
	Help       string   `json:"help,omitempty"`
}

// Registration is command-schema metadata derived from the definitions used
// by the parser itself.
type Registration struct {
	Program string               `json:"program"`
	Command string               `json:"command"`
	Summary string               `json:"summary,omitempty"`
	Options []OptionRegistration `json:"options"`
}

type valueKind string

const (
	kindString  valueKind = "string"
	kindInteger valueKind = "integer"
	kindBool    valueKind = "boolean"
	kindJSON    valueKind = "json_object"
	kindHelp    valueKind = "help"
)

type optionDefinition struct {
	name         string
	flags        []string
	metavar      string
	kind         valueKind
	positional   bool
	required     bool
	repeatable   bool
	hasDefault   bool
	defaultValue any
	help         string
}

type commandDefinition struct {
	name              string
	help              string
	children          []*commandDefinition
	options           []optionDefinition
	allowDynamicFlags bool
	capability        func(map[string]any, Config) (string, map[string]any, error)
	handleResult      func(json.RawMessage, map[string]any, Config) (any, error)
}

var helpOption = optionDefinition{
	name: "help", flags: []string{"-h", "--help"}, kind: kindHelp,
	help: "show this help message and exit",
}

var commandRoot = buildCommands()

func buildCommands() *commandDefinition {
	simple := func(name, help, capability string) *commandDefinition {
		return &commandDefinition{
			name: name,
			help: help,
			capability: func(map[string]any, Config) (string, map[string]any, error) {
				return capability, map[string]any{}, nil
			},
		}
	}
	catalog := simple("catalog", "List capabilities", "catalog.list")
	invoke := &commandDefinition{
		name: "invoke",
		help: "Call a capability by id",
		options: []optionDefinition{
			{name: "capability", metavar: "capability", kind: kindString, positional: true, required: true},
			{name: "input", flags: []string{"--input"}, metavar: "INPUT", kind: kindJSON, help: "JSON object"},
			{name: "input_file", flags: []string{"--input-file"}, metavar: "INPUT_FILE", kind: kindString, help: "Read JSON object from UTF-8 file"},
		},
		capability: func(values map[string]any, config Config) (string, map[string]any, error) {
			hasInput := values["input"] != nil
			hasInputFile := values["input_file"] != nil
			if hasInput && hasInputFile {
				return "", nil, errors.New("cannot provide both --input and --input-file")
			}
			var payload map[string]any
			if hasInputFile {
				filePath, _ := values["input_file"].(string)
				var err error
				payload, err = readInputFile(filePath, config)
				if err != nil {
					return "", nil, err
				}
			} else if hasInput {
				var err error
				payload, err = decodeObject(values["input"].(string))
				if err != nil {
					if err.Error() == "--input must be a JSON object" {
						return "", nil, err
					}
					return "", nil, fmt.Errorf("invalid --input JSON: %w", err)
				}
			} else {
				payload = make(map[string]any)
			}
			return values["capability"].(string), payload, nil
		},
	}
	sessionsList := simple("list", "List sessions", "sessions.list")
	sessionsSearch := &commandDefinition{
		name: "search",
		help: "Search sessions",
		options: []optionDefinition{
			{name: "q", metavar: "q", kind: kindString, positional: true, required: true},
			{name: "limit", flags: []string{"--limit"}, metavar: "LIMIT", kind: kindInteger},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"q": values["q"]}
			if limit, ok := values["limit"]; ok && limit != nil {
				payload["limit"] = limit
			}
			return "sessions.search", payload, nil
		},
	}
	sessionsRead := &commandDefinition{
		name: "read",
		help: "Read session messages",
		options: []optionDefinition{
			{name: "key", flags: []string{"--key"}, metavar: "KEY", kind: kindString},
			{name: "agent_id", flags: []string{"--agent-id"}, metavar: "AGENT_ID", kind: kindString},
			{name: "session_id", flags: []string{"--session-id"}, metavar: "SESSION_ID", kind: kindString},
			{name: "before", flags: []string{"--before"}, metavar: "BEFORE", kind: kindString},
			{name: "limit", flags: []string{"--limit"}, metavar: "LIMIT", kind: kindInteger, hasDefault: true, defaultValue: 80},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"limit": values["limit"]}
			for _, name := range []string{"key", "agent_id", "session_id", "before"} {
				if value, ok := values[name]; ok && value != "" {
					payload[name] = value
				}
			}
			return "sessions.read", payload, nil
		},
	}

	spawnOptions := []optionDefinition{
		{name: "operation_id", flags: []string{"--operation-id"}, metavar: "OPERATION_ID", kind: kindString, required: true, help: "Unique operation ID"},
		{name: "agent_id", flags: []string{"--agent-id", "--agent"}, metavar: "AGENT_ID", kind: kindString, help: "Target agent ID (optional when high-sensitivity rules auto-route to codex)"},
		{name: "title", flags: []string{"--title"}, metavar: "TITLE", kind: kindString, help: "Session title"},
		{name: "workspace", flags: []string{"--workspace"}, metavar: "WORKSPACE", kind: kindString, help: "Target workspace path"},
		{name: "project", flags: []string{"--project", "--project-key"}, metavar: "PROJECT", kind: kindString, help: "Target sidebar project name, project_id, or project_key"},
		{name: "model", flags: []string{"--model"}, metavar: "MODEL", kind: kindString, help: "Model name"},
		{name: "provider", flags: []string{"--provider"}, metavar: "PROVIDER", kind: kindString, help: "Model provider"},
		{name: "effort", flags: []string{"--effort"}, metavar: "EFFORT", kind: kindString, help: "Reasoning effort level"},
		{name: "prompt", flags: []string{"--prompt"}, metavar: "PROMPT", kind: kindString, help: "Initial prompt text"},
		{name: "prompt_file", flags: []string{"--prompt-file"}, metavar: "PROMPT_FILE", kind: kindString, help: "Read prompt text from UTF-8 file"},
		{name: "attach", flags: []string{"--attach", "--attach-path"}, metavar: "PATH", kind: kindString, repeatable: true, help: "Optional file path(s) evaluated by high-sensitivity guardrail (repeatable or comma-separated)"},
		{name: "allow_non_masked", flags: []string{"--allow-non-masked"}, kind: kindBool, help: "Explicitly allow routing a high-sensitivity task to a non-codex agent"},
		{name: "no_shared_profile", flags: []string{"--no-shared-profile"}, kind: kindBool, help: "Skip injecting project/tag shared work preference pack into the first prompt"},
		{name: "notify_on_complete", flags: []string{"--notify-on-complete"}, kind: kindBool, help: "Watch child session and automatically wake caller with final summary upon completion"},
		{name: "watch_timeout", flags: []string{"--watch-timeout"}, metavar: "SECONDS", kind: kindInteger, help: "Optional watch timeout in seconds when --notify-on-complete is set (default 1800)"},
	}

	spawnCapability := func(values map[string]any, config Config) (string, map[string]any, error) {
		promptText, err := resolvePrompt(values, config)
		if err != nil {
			return "", nil, err
		}
		opID, _ := values["operation_id"].(string)
		agentID, _ := values["agent_id"].(string)
		if containsWhitespace(opID) {
			return "", nil, fmt.Errorf("operation_id contains illegal whitespace: %q", opID)
		}
		if agentID != "" && containsWhitespace(agentID) {
			return "", nil, fmt.Errorf("agent_id contains illegal whitespace: %q", agentID)
		}
		payload := map[string]any{
			"operation_id": opID,
		}
		if agentID != "" {
			payload["agent_id"] = agentID
		}
		for _, key := range []string{"title", "workspace", "project", "model", "provider", "effort"} {
			if value, ok := values[key]; ok {
				if str, ok := value.(string); ok && strings.TrimSpace(str) != "" {
					payload[key] = strings.TrimSpace(str)
				}
			}
		}
		if promptText != "" {
			payload["prompt"] = promptText
		}
		if rawAttach, ok := values["attach"].([]string); ok && len(rawAttach) > 0 {
			var paths []string
			for _, item := range rawAttach {
				for _, part := range strings.Split(item, ",") {
					if p := strings.TrimSpace(part); p != "" {
						paths = append(paths, p)
					}
				}
			}
			if len(paths) > 0 {
				payload["attach_paths"] = paths
			}
		}
		if b, ok := values["allow_non_masked"].(bool); ok && b {
			payload["allow_non_masked"] = true
		}
		if b, ok := values["no_shared_profile"].(bool); ok && b {
			payload["no_shared_profile"] = true
		}
		if b, ok := values["notify_on_complete"].(bool); ok && b {
			payload["notify_on_complete"] = true
		}
		if secs, ok := values["watch_timeout"].(int); ok && secs > 0 {
			payload["watch_timeout_seconds"] = secs
		}
		return "sessions.delegate", payload, nil
	}

	sessionsSpawn := &commandDefinition{
		name:       "spawn",
		help:       "Spawn or delegate a task to an agent",
		options:    spawnOptions,
		capability: spawnCapability,
	}
	sessionsDelegate := &commandDefinition{
		name:       "delegate",
		help:       "Spawn or delegate a task to an agent",
		options:    spawnOptions,
		capability: spawnCapability,
	}

	sessionsOperation := &commandDefinition{
		name: "operation",
		help: "Query operation status",
		options: []optionDefinition{
			{name: "operation_id", flags: []string{"--operation-id"}, metavar: "OPERATION_ID", kind: kindString, required: true, help: "Operation ID"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			return "sessions.operation", map[string]any{
				"operation_id": values["operation_id"],
			}, nil
		},
	}

	sessionsSend := &commandDefinition{
		name: "send",
		help: "Send prompt instruction to a session",
		options: []optionDefinition{
			{name: "key", flags: []string{"--key"}, metavar: "KEY", kind: kindString, help: "Session key"},
			{name: "agent_id", flags: []string{"--agent-id"}, metavar: "AGENT_ID", kind: kindString, help: "Agent ID"},
			{name: "session_id", flags: []string{"--session-id"}, metavar: "SESSION_ID", kind: kindString, help: "Session ID"},
			{name: "command_id", flags: []string{"--command-id"}, metavar: "COMMAND_ID", kind: kindString, help: "Client command ID for idempotency"},
			{name: "text", flags: []string{"--text", "--prompt"}, metavar: "TEXT", kind: kindString, help: "Instruction text"},
			{name: "prompt_file", flags: []string{"--prompt-file"}, metavar: "PROMPT_FILE", kind: kindString, help: "Instruction text from UTF-8 file"},
		},
		capability: func(values map[string]any, config Config) (string, map[string]any, error) {
			text, err := resolvePrompt(values, config)
			if err != nil {
				return "", nil, err
			}
			if text == "" {
				if t, ok := values["text"].(string); ok {
					text = t
				}
			}
			payload := map[string]any{}
			for _, name := range []string{"key", "agent_id", "session_id", "command_id"} {
				if value, ok := values[name]; ok && value != "" {
					payload[name] = value
				}
			}
			if text != "" {
				payload["text"] = text
			}
			return "sessions.send", payload, nil
		},
	}

	sessionsStop := &commandDefinition{
		name: "stop",
		help: "Stop or interrupt a running session",
		options: []optionDefinition{
			{name: "key", flags: []string{"--key"}, metavar: "KEY", kind: kindString, help: "Session key"},
			{name: "agent_id", flags: []string{"--agent-id"}, metavar: "AGENT_ID", kind: kindString, help: "Agent ID"},
			{name: "session_id", flags: []string{"--session-id"}, metavar: "SESSION_ID", kind: kindString, help: "Session ID"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			for _, name := range []string{"key", "agent_id", "session_id"} {
				if value, ok := values[name]; ok && value != "" {
					payload[name] = value
				}
			}
			return "sessions.stop", payload, nil
		},
	}

	sessionsDelete := &commandDefinition{
		name: "delete",
		help: "Delete one or more sessions",
		options: []optionDefinition{
			{name: "key", flags: []string{"--key"}, metavar: "KEY", kind: kindString, help: "Session key"},
			{name: "agent_id", flags: []string{"--agent-id"}, metavar: "AGENT_ID", kind: kindString, help: "Agent ID"},
			{name: "session_id", flags: []string{"--session-id"}, metavar: "SESSION_ID", kind: kindString, help: "Session ID"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			for _, name := range []string{"key", "agent_id", "session_id"} {
				if value, ok := values[name]; ok && value != "" {
					payload[name] = value
				}
			}
			return "sessions.delete", payload, nil
		},
	}

	buildBatchSessionPayload := func(values map[string]any) map[string]any {
		payload := map[string]any{}
		if keys, ok := values["key"].([]string); ok && len(keys) > 0 {
			var flat []string
			for _, item := range keys {
				if trimmed := strings.TrimSpace(item); trimmed != "" {
					flat = append(flat, trimmed)
				}
			}
			if len(flat) == 1 {
				payload["key"] = flat[0]
			} else if len(flat) > 1 {
				payload["keys"] = flat
			}
		}
		for _, name := range []string{"agent_id", "session_id"} {
			if value, ok := values[name].(string); ok && strings.TrimSpace(value) != "" {
				payload[name] = strings.TrimSpace(value)
			}
		}
		return payload
	}

	sessionsArchive := &commandDefinition{
		name: "archive",
		help: "Archive one or more idle sessions (closes worker RAM while preserving history and token stats)",
		options: []optionDefinition{
			{name: "key", flags: []string{"--key"}, metavar: "KEY", kind: kindString, repeatable: true, help: "Session key to archive (repeatable)"},
			{name: "agent_id", flags: []string{"--agent-id"}, metavar: "AGENT_ID", kind: kindString, help: "Agent ID"},
			{name: "session_id", flags: []string{"--session-id"}, metavar: "SESSION_ID", kind: kindString, help: "Session ID"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			return "sessions.archive", buildBatchSessionPayload(values), nil
		},
	}

	sessionsUnarchive := &commandDefinition{
		name: "unarchive",
		help: "Restore one or more archived sessions back to the active list",
		options: []optionDefinition{
			{name: "key", flags: []string{"--key"}, metavar: "KEY", kind: kindString, repeatable: true, help: "Session key to unarchive (repeatable)"},
			{name: "agent_id", flags: []string{"--agent-id"}, metavar: "AGENT_ID", kind: kindString, help: "Agent ID"},
			{name: "session_id", flags: []string{"--session-id"}, metavar: "SESSION_ID", kind: kindString, help: "Session ID"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			return "sessions.unarchive", buildBatchSessionPayload(values), nil
		},
	}

	sessionsHandoff := &commandDefinition{
		name: "handoff",
		help: "Create a fresh handoff session carrying context from an idle source session, optionally migrating schedules and archiving the source",
		options: []optionDefinition{
			{name: "key", flags: []string{"--key"}, metavar: "KEY", kind: kindString, help: "Source session key (agent_id::session_id)"},
			{name: "agent_id", flags: []string{"--agent-id"}, metavar: "AGENT_ID", kind: kindString, help: "Source agent ID if --key is omitted"},
			{name: "session_id", flags: []string{"--session-id"}, metavar: "SESSION_ID", kind: kindString, help: "Source session ID if --key is omitted"},
			{name: "target_agent_id", flags: []string{"--target-agent-id"}, metavar: "TARGET_AGENT_ID", kind: kindString, help: "Target agent ID in the same environment (defaults to source agent)"},
			{name: "provider", flags: []string{"--provider"}, metavar: "PROVIDER", kind: kindString, help: "Optional model provider override"},
			{name: "model", flags: []string{"--model"}, metavar: "MODEL", kind: kindString, help: "Optional model override"},
			{name: "effort", flags: []string{"--effort"}, metavar: "EFFORT", kind: kindString, help: "Optional reasoning effort override for non-Antigravity targets"},
			{name: "operation_id", flags: []string{"--operation-id"}, metavar: "OP_ID", kind: kindString, help: "Optional idempotent operation ID"},
			{name: "no_archive", flags: []string{"--no-archive"}, kind: kindBool, help: "Keep source session active instead of auto-archiving after handoff"},
			{name: "no_migrate_schedules", flags: []string{"--no-migrate-schedules"}, kind: kindBool, help: "Do not migrate bound schedules from the source session"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			for _, name := range []string{"key", "agent_id", "session_id", "target_agent_id", "provider", "model", "effort", "operation_id"} {
				if value, ok := values[name].(string); ok && strings.TrimSpace(value) != "" {
					payload[name] = strings.TrimSpace(value)
				}
			}
			if _, hasKey := payload["key"]; !hasKey {
				_, hasAgent := payload["agent_id"]
				_, hasSess := payload["session_id"]
				if !hasAgent || !hasSess {
					return "", nil, errors.New("--key or both --agent-id and --session-id are required")
				}
			}
			if noArch, _ := values["no_archive"].(bool); noArch {
				payload["archive_source"] = false
			}
			if noMig, _ := values["no_migrate_schedules"].(bool); noMig {
				payload["migrate_schedules"] = false
			}
			return "sessions.handoff", payload, nil
		},
	}

	sessionsTree := &commandDefinition{
		name: "tree",
		help: "Query session hierarchy and satellite DAG topology",
		options: []optionDefinition{
			{name: "key", flags: []string{"--key"}, metavar: "KEY", kind: kindString, help: "Root session key"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if key, ok := values["key"].(string); ok && key != "" {
				payload["key"] = key
			}
			return "sessions.tree", payload, nil
		},
	}

	sessionsWatch := &commandDefinition{
		name: "watch",
		help: "Watch a child session and automatically wake the current session upon completion or error",
		options: []optionDefinition{
			{name: "key", flags: []string{"--key"}, metavar: "KEY", kind: kindString, help: "Target child session key (agent_id::session_id)"},
			{name: "agent_id", flags: []string{"--agent-id"}, metavar: "AGENT_ID", kind: kindString, help: "Target child agent ID if --key is omitted"},
			{name: "session_id", flags: []string{"--session-id"}, metavar: "SESSION_ID", kind: kindString, help: "Target child session ID if --key is omitted"},
			{name: "timeout", flags: []string{"--timeout", "--timeout-seconds"}, metavar: "SECONDS", kind: kindInteger, help: "Watch timeout in seconds (default 1800, max 7200)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			for _, k := range []string{"key", "agent_id", "session_id"} {
				if s, ok := values[k].(string); ok && strings.TrimSpace(s) != "" {
					payload[k] = strings.TrimSpace(s)
				}
			}
			if _, hasKey := payload["key"]; !hasKey {
				if payload["agent_id"] == nil || payload["session_id"] == nil {
					return "", nil, errors.New("provide --key (agent_id::session_id) or both --agent-id and --session-id")
				}
			}
			if secs, ok := values["timeout"].(int); ok && secs > 0 {
				payload["timeout_seconds"] = secs
			}
			return "sessions.watch", payload, nil
		},
	}

	sessionsUnwatch := &commandDefinition{
		name: "unwatch",
		help: "Cancel an active child-session completion watch",
		options: []optionDefinition{
			{name: "watch_id", flags: []string{"--watch-id", "--id"}, metavar: "WATCH_ID", kind: kindString, help: "Watch ID to cancel"},
			{name: "key", flags: []string{"--key"}, metavar: "KEY", kind: kindString, help: "Watched child session key (agent_id::session_id)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if id, ok := values["watch_id"].(string); ok && strings.TrimSpace(id) != "" {
				payload["watch_id"] = strings.TrimSpace(id)
			}
			if k, ok := values["key"].(string); ok && strings.TrimSpace(k) != "" {
				payload["key"] = strings.TrimSpace(k)
			}
			if len(payload) == 0 {
				return "", nil, errors.New("--watch-id or --key is required")
			}
			return "sessions.unwatch", payload, nil
		},
	}

	sessionsWatches := simple("watches", "List active and recently completed child-session watches", "sessions.watches")

	sessionsDigest := &commandDefinition{
		name: "digest",
		help: "Read-only cross-project shadow-learning daily digest across active non-ephemeral sessions",
		options: []optionDefinition{
			{name: "tag", flags: []string{"--tag", "--tags"}, metavar: "TAG", kind: kindString, repeatable: true, help: "Business tag filter (e.g. 公司; repeatable or comma-separated)"},
			{name: "project", flags: []string{"--project", "--projects"}, metavar: "LIST", kind: kindString, repeatable: true, help: "Explicit project name/key allowlist (repeatable or comma-separated; combinable with --tag)"},
			{name: "since", flags: []string{"--since"}, metavar: "TIME", kind: kindString, help: "RFC3339 timestamp or relative duration such as 24h or 7d (default 24h)"},
			{name: "limit", flags: []string{"--limit"}, metavar: "N", kind: kindInteger, help: "Maximum number of sessions to summarize (default 30, max 100)"},
			{name: "max_chars", flags: []string{"--max-chars-per-session"}, metavar: "N", kind: kindInteger, help: "Maximum characters per session summary (default 1200)"},
			{name: "match_mode", flags: []string{"--match-mode"}, metavar: "MODE", kind: kindString, help: "Combine mode when both --tag and --project are passed: union (default) or intersect"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if tags, ok := values["tag"].([]string); ok && len(tags) > 0 {
				var flat []string
				for _, item := range tags {
					for _, p := range strings.Split(item, ",") {
						if t := strings.TrimSpace(p); t != "" {
							flat = append(flat, t)
						}
					}
				}
				if len(flat) > 0 {
					payload["tags"] = flat
				}
			}
			if projects, ok := values["project"].([]string); ok && len(projects) > 0 {
				var flat []string
				for _, item := range projects {
					for _, p := range strings.Split(item, ",") {
						if pr := strings.TrimSpace(p); pr != "" {
							flat = append(flat, pr)
						}
					}
				}
				if len(flat) > 0 {
					payload["projects"] = flat
				}
			}
			if s, ok := values["since"].(string); ok && strings.TrimSpace(s) != "" {
				payload["since"] = strings.TrimSpace(s)
			}
			if n, ok := values["limit"].(int); ok && n > 0 {
				payload["limit"] = n
			}
			if n, ok := values["max_chars"].(int); ok && n > 0 {
				payload["max_chars_per_session"] = n
			}
			if m, ok := values["match_mode"].(string); ok && strings.TrimSpace(m) != "" {
				payload["match_mode"] = strings.TrimSpace(m)
			}
			return "sessions.digest", payload, nil
		},
	}

	sessions := &commandDefinition{
		name: "sessions",
		children: []*commandDefinition{
			sessionsList,
			sessionsSearch,
			sessionsRead,
			sessionsDigest,
			sessionsSpawn,
			sessionsDelegate,
			sessionsOperation,
			sessionsSend,
			sessionsStop,
			sessionsDelete,
			sessionsArchive,
			sessionsUnarchive,
			sessionsHandoff,
			sessionsTree,
			sessionsWatch,
			sessionsUnwatch,
			sessionsWatches,
		},
	}

	bind := &commandDefinition{
		name: "bind",
		help: "Write caller configuration file for an agent profile",
		options: []optionDefinition{
			{name: "agent_id", flags: []string{"--agent-id"}, metavar: "AGENT_ID", kind: kindString, required: true, help: "Caller agent ID (e.g. hermes, codex)"},
			{name: "connection_id", flags: []string{"--connection-id"}, metavar: "CONNECTION_ID", kind: kindString, hasDefault: true, defaultValue: "local", help: "Caller connection ID"},
			{name: "profile_name", flags: []string{"--profile-name"}, metavar: "PROFILE_NAME", kind: kindString, hasDefault: true, defaultValue: "default", help: "Caller profile name"},
			{name: "runtime", flags: []string{"--runtime"}, metavar: "RUNTIME", kind: kindString, hasDefault: true, defaultValue: "hermes", help: "Caller runtime"},
			{name: "output", flags: []string{"--output"}, metavar: "OUTPUT_FILE", kind: kindString, required: true, help: "Target caller config JSON file path"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			agentID := values["agent_id"].(string)
			connID := values["connection_id"].(string)
			profName := values["profile_name"].(string)
			runtime := values["runtime"].(string)
			outputPath := values["output"].(string)

			for _, item := range []struct{ label, val string }{
				{"agent_id", agentID},
				{"connection_id", connID},
				{"profile_name", profName},
				{"runtime", runtime},
			} {
				if containsWhitespace(item.val) {
					return "", nil, fmt.Errorf("%s contains illegal whitespace: %q", item.label, item.val)
				}
			}

			cfg := map[string]string{
				"agent_id":      agentID,
				"connection_id": connID,
				"profile_name":  profName,
				"runtime":       runtime,
			}
			data, err := json.MarshalIndent(cfg, "", "  ")
			if err != nil {
				return "", nil, fmt.Errorf("marshal caller config: %w", err)
			}
			data = append(data, '\n')
			if err := os.WriteFile(outputPath, data, 0600); err != nil {
				return "", nil, fmt.Errorf("write caller config %s: %w", outputPath, err)
			}
			return "", map[string]any{
				"status": "bound",
				"path":   outputPath,
				"caller": cfg,
			}, nil
		},
	}

	browserSessionOpt := optionDefinition{
		name: "session_key", flags: []string{"--session-key", "--key"}, metavar: "SESSION_KEY", kind: kindString, help: "Session key (default from caller)",
	}
	browserTargetOpt := optionDefinition{
		name: "target_id", flags: []string{"--target-id"}, metavar: "TARGET_ID", kind: kindString, help: "Optional tab target ID",
	}
	withBrowserScope := func(payload map[string]any, values map[string]any) map[string]any {
		if sKey, ok := values["session_key"].(string); ok && sKey != "" {
			payload["session_key"] = sKey
		}
		if tID, ok := values["target_id"].(string); ok && tID != "" {
			payload["target_id"] = tID
		}
		return payload
	}

	browserEval := &commandDefinition{
		name: "eval",
		help: "Evaluate JavaScript expression via browser CDP",
		options: []optionDefinition{
			{name: "expr", flags: []string{"--expr", "-e"}, metavar: "JS", kind: kindString, help: "Inline JavaScript expression"},
			{name: "script_file", flags: []string{"--script-file"}, metavar: "SCRIPT_FILE", kind: kindString, help: "Read JavaScript from UTF-8 file"},
			browserSessionOpt,
		},
		capability: func(values map[string]any, config Config) (string, map[string]any, error) {
			expr, hasExpr := values["expr"].(string)
			scriptPath, hasFile := values["script_file"].(string)
			if hasExpr && hasFile {
				return "", nil, errors.New("cannot provide both --expr and --script-file")
			}
			if !hasExpr && !hasFile {
				return "", nil, errors.New("either --expr or --script-file is required")
			}
			code := expr
			if hasFile {
				readFile := config.ReadFile
				if readFile == nil {
					readFile = os.ReadFile
				}
				data, err := readFile(scriptPath)
				if err != nil {
					return "", nil, fmt.Errorf("read --script-file %s: %w", scriptPath, err)
				}
				limit := config.MaxBodyBytes
				if limit <= 0 {
					limit = defaultMaxBodyBytes
				}
				if int64(len(data)) > limit {
					return "", nil, fmt.Errorf("--script-file %s exceeds maximum size of %d bytes", scriptPath, limit)
				}
				if !utf8.Valid(data) {
					return "", nil, fmt.Errorf("--script-file %s contains invalid UTF-8", scriptPath)
				}
				code = string(data)
			}
			payload := map[string]any{
				"method": "Runtime.evaluate",
				"params": map[string]any{
					"expression":    code,
					"awaitPromise":  true,
					"returnByValue": true,
				},
			}
			if sKey, ok := values["session_key"].(string); ok && sKey != "" {
				payload["session_key"] = sKey
			}
			return "browser.cdp", payload, nil
		},
	}

	browserOpen := &commandDefinition{
		name: "open",
		help: "Open a URL in this session's browser tab (auto-adopts matching unowned tab unless --new-tab or --no-adopt is set)",
		options: []optionDefinition{
			{name: "url", flags: []string{"--url"}, metavar: "URL", kind: kindString, required: true, help: "Target http/https URL"},
			{name: "new_tab", flags: []string{"--new-tab"}, kind: kindBool, help: "Open in a new tab"},
			{name: "no_adopt", flags: []string{"--no-adopt"}, kind: kindBool, help: "Do not auto-adopt an existing unowned browser tab"},
			browserTargetOpt,
			browserSessionOpt,
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"action": "open", "url": values["url"]}
			if newTab, _ := values["new_tab"].(bool); newTab {
				payload["new_tab"] = true
			}
			if noAdopt, _ := values["no_adopt"].(bool); noAdopt {
				payload["no_adopt"] = true
			}
			return "browser.action", withBrowserScope(payload, values), nil
		},
	}

	browserSnapshot := &commandDefinition{
		name: "snapshot",
		help: "Inspect page text and numbered interactive elements (refs e1, e2, ...)",
		options: []optionDefinition{
			{name: "selector", flags: []string{"--selector", "-s"}, metavar: "SELECTOR", kind: kindString, help: "Optional CSS root selector"},
			{name: "max_elements", flags: []string{"--max-elements"}, metavar: "N", kind: kindInteger, help: "Max interactive elements (default 80)"},
			{name: "max_text", flags: []string{"--max-text"}, metavar: "CHARS", kind: kindInteger, help: "Max visible text characters (default 4000)"},
			browserTargetOpt,
			browserSessionOpt,
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"action": "snapshot"}
			if s, ok := values["selector"].(string); ok && s != "" {
				payload["selector"] = s
			}
			if n, ok := values["max_elements"]; ok && n != nil {
				payload["max_elements"] = n
			}
			if n, ok := values["max_text"]; ok && n != nil {
				payload["max_text"] = n
			}
			return "browser.action", withBrowserScope(payload, values), nil
		},
	}

	browserClick := &commandDefinition{
		name: "click",
		help: "Click an element by snapshot ref, CSS selector, visible text, or coordinates",
		options: []optionDefinition{
			{name: "ref", flags: []string{"--ref"}, metavar: "REF", kind: kindString, help: "Element ref from browser snapshot (e.g. e1)"},
			{name: "selector", flags: []string{"--selector", "-s"}, metavar: "SELECTOR", kind: kindString, help: "CSS selector"},
			{name: "text", flags: []string{"--text"}, metavar: "TEXT", kind: kindString, help: "Visible button/link text"},
			{name: "x", flags: []string{"--x"}, metavar: "X", kind: kindInteger, help: "Viewport X coordinate"},
			{name: "y", flags: []string{"--y"}, metavar: "Y", kind: kindInteger, help: "Viewport Y coordinate"},
			{name: "button", flags: []string{"--button"}, metavar: "BUTTON", kind: kindString, help: "Mouse button: left, right, middle"},
			{name: "double", flags: []string{"--double"}, kind: kindBool, help: "Double-click"},
			browserTargetOpt,
			browserSessionOpt,
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"action": "click"}
			for _, k := range []string{"ref", "selector", "text", "button"} {
				if v, ok := values[k].(string); ok && v != "" {
					payload[k] = v
				}
			}
			if x, ok := values["x"]; ok && x != nil {
				payload["x"] = x
			}
			if y, ok := values["y"]; ok && y != nil {
				payload["y"] = y
			}
			if dbl, _ := values["double"].(bool); dbl {
				payload["double"] = true
			}
			if payload["ref"] == nil && payload["selector"] == nil && payload["text"] == nil && (payload["x"] == nil || payload["y"] == nil) {
				return "", nil, errors.New("click requires --ref, --selector, --text, or both --x and --y")
			}
			return "browser.action", withBrowserScope(payload, values), nil
		},
	}

	browserFill := &commandDefinition{
		name: "fill",
		help: "Fill an input, textarea, or select element",
		options: []optionDefinition{
			{name: "ref", flags: []string{"--ref"}, metavar: "REF", kind: kindString, help: "Element ref from browser snapshot (e.g. e2)"},
			{name: "selector", flags: []string{"--selector", "-s"}, metavar: "SELECTOR", kind: kindString, help: "CSS selector"},
			{name: "label", flags: []string{"--label"}, metavar: "LABEL", kind: kindString, help: "Field label, placeholder, or aria-label"},
			{name: "value", flags: []string{"--value", "-v"}, metavar: "VALUE", kind: kindString, required: true, help: "Text or option value to enter"},
			{name: "no_clear", flags: []string{"--no-clear"}, kind: kindBool, help: "Append instead of clearing existing value"},
			{name: "submit", flags: []string{"--submit"}, kind: kindBool, help: "Press Enter after filling"},
			browserTargetOpt,
			browserSessionOpt,
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"action": "fill", "value": values["value"]}
			for _, k := range []string{"ref", "selector", "label"} {
				if v, ok := values[k].(string); ok && v != "" {
					payload[k] = v
				}
			}
			if payload["ref"] == nil && payload["selector"] == nil && payload["label"] == nil {
				return "", nil, errors.New("fill requires --ref, --selector, or --label")
			}
			if noClear, _ := values["no_clear"].(bool); noClear {
				payload["clear"] = false
			}
			if sub, _ := values["submit"].(bool); sub {
				payload["submit"] = true
			}
			return "browser.action", withBrowserScope(payload, values), nil
		},
	}

	browserPress := &commandDefinition{
		name: "press",
		help: "Press a keyboard key or shortcut (e.g. Enter, Escape, Tab, Control+a)",
		options: []optionDefinition{
			{name: "key", flags: []string{"--key", "-k"}, metavar: "KEY", kind: kindString, required: true, help: "Key or chord (e.g. Enter, Escape, Tab, Control+a)"},
			browserTargetOpt,
			{name: "session_key", flags: []string{"--session-key"}, metavar: "SESSION_KEY", kind: kindString, help: "Session key (default from caller)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"action": "press", "key": values["key"]}
			return "browser.action", withBrowserScope(payload, values), nil
		},
	}

	browserScroll := &commandDefinition{
		name: "scroll",
		help: "Scroll the page or bring a selector into view",
		options: []optionDefinition{
			{name: "direction", flags: []string{"--direction", "-d"}, metavar: "DIR", kind: kindString, help: "Direction: down, up, top, bottom"},
			{name: "amount", flags: []string{"--amount"}, metavar: "PX", kind: kindInteger, help: "Scroll distance in pixels (default 600)"},
			{name: "selector", flags: []string{"--selector", "-s"}, metavar: "SELECTOR", kind: kindString, help: "Optional element selector to scroll"},
			browserTargetOpt,
			browserSessionOpt,
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"action": "scroll"}
			if d, ok := values["direction"].(string); ok && d != "" {
				payload["direction"] = d
			}
			if n, ok := values["amount"]; ok && n != nil {
				payload["amount"] = n
			}
			if s, ok := values["selector"].(string); ok && s != "" {
				payload["selector"] = s
			}
			return "browser.action", withBrowserScope(payload, values), nil
		},
	}

	browserWait := &commandDefinition{
		name: "wait",
		help: "Wait for a selector, text, URL substring, or fixed duration",
		options: []optionDefinition{
			{name: "selector", flags: []string{"--selector", "-s"}, metavar: "SELECTOR", kind: kindString, help: "Wait until CSS selector is visible"},
			{name: "text", flags: []string{"--text"}, metavar: "TEXT", kind: kindString, help: "Wait until page contains text"},
			{name: "url", flags: []string{"--url"}, metavar: "URL", kind: kindString, help: "Wait until URL contains substring"},
			{name: "ms", flags: []string{"--ms"}, metavar: "MS", kind: kindInteger, help: "Fixed sleep milliseconds (max 30000)"},
			{name: "timeout", flags: []string{"--timeout"}, metavar: "MS", kind: kindInteger, help: "Condition timeout milliseconds (default 10000, max 30000)"},
			browserTargetOpt,
			browserSessionOpt,
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"action": "wait"}
			for _, k := range []string{"selector", "text", "url"} {
				if v, ok := values[k].(string); ok && v != "" {
					payload[k] = v
				}
			}
			if ms, ok := values["ms"]; ok && ms != nil {
				payload["ms"] = ms
			}
			if timeout, ok := values["timeout"]; ok && timeout != nil {
				payload["timeout_ms"] = timeout
			}
			if payload["selector"] == nil && payload["text"] == nil && payload["url"] == nil && payload["ms"] == nil {
				return "", nil, errors.New("wait requires --selector, --text, --url, or --ms")
			}
			return "browser.action", withBrowserScope(payload, values), nil
		},
	}

	browserTabs := &commandDefinition{
		name: "tabs",
		help: "List (including unowned tabs), create, select, adopt, detach, or close tabs in this browser session",
		options: []optionDefinition{
			{name: "new_url", flags: []string{"--new"}, metavar: "URL", kind: kindString, help: "Open a new tab (pass URL or about:blank)"},
			{name: "select_id", flags: []string{"--select"}, metavar: "TARGET_ID", kind: kindString, help: "Switch active tab to TARGET_ID"},
			{name: "adopt_id", flags: []string{"--adopt"}, metavar: "TARGET_ID", kind: kindString, help: "Adopt an existing unowned tab TARGET_ID into this session without reloading"},
			{name: "adopt_url", flags: []string{"--adopt-url"}, metavar: "URL", kind: kindString, help: "Adopt an existing unowned tab matching URL without reloading"},
			{name: "detach_id", flags: []string{"--detach"}, metavar: "TARGET_ID", kind: kindString, help: "Release ownership of TARGET_ID without closing the tab"},
			{name: "close_id", flags: []string{"--close"}, metavar: "TARGET_ID", kind: kindString, help: "Close tab TARGET_ID"},
			browserSessionOpt,
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{"action": "tabs"}
			if u, ok := values["new_url"].(string); ok {
				payload["action"] = "new_tab"
				payload["url"] = u
			} else if sid, ok := values["select_id"].(string); ok && sid != "" {
				payload["action"] = "select_tab"
				payload["target_id"] = sid
			} else if aid, ok := values["adopt_id"].(string); ok && aid != "" {
				payload["action"] = "adopt_tab"
				payload["target_id"] = aid
			} else if aurl, ok := values["adopt_url"].(string); ok && aurl != "" {
				payload["action"] = "adopt_tab"
				payload["url"] = aurl
			} else if did, ok := values["detach_id"].(string); ok && did != "" {
				payload["action"] = "detach_tab"
				payload["target_id"] = did
			} else if cid, ok := values["close_id"].(string); ok && cid != "" {
				payload["action"] = "close_tab"
				payload["target_id"] = cid
			}
			return "browser.action", withBrowserScope(payload, values), nil
		},
	}

	browserNavAction := func(name, help string) *commandDefinition {
		return &commandDefinition{
			name:    name,
			help:    help,
			options: []optionDefinition{browserTargetOpt, browserSessionOpt},
			capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
				return "browser.action", withBrowserScope(map[string]any{"action": name}, values), nil
			},
		}
	}

	browserDiagnostics := browserNavAction("diagnostics", "Read console and network errors for this session's browser tab")
	browserBack := browserNavAction("back", "Navigate back in browser history")
	browserForward := browserNavAction("forward", "Navigate forward in browser history")
	browserReload := browserNavAction("reload", "Reload the current browser tab")

	browserScreenshot := &commandDefinition{
		name: "screenshot",
		help: "Capture browser screenshot",
		options: []optionDefinition{
			{name: "output", flags: []string{"--output", "-o", "--output-file"}, metavar: "OUTPUT_FILE", kind: kindString, help: "Save screenshot image to file"},
			{name: "session_key", flags: []string{"--session-key", "--key"}, metavar: "SESSION_KEY", kind: kindString, help: "Session key (default from caller)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if sKey, ok := values["session_key"].(string); ok && sKey != "" {
				payload["session_key"] = sKey
			}
			return "browser.screenshot", payload, nil
		},
		handleResult: func(raw json.RawMessage, values map[string]any, _ Config) (any, error) {
			outputPath, _ := values["output"].(string)
			if outputPath == "" {
				return raw, nil
			}
			var snapMap map[string]any
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.UseNumber()
			if err := dec.Decode(&snapMap); err != nil {
				return nil, fmt.Errorf("decode screenshot response: %w", err)
			}
			b64Str, ok := snapMap["screenshot"].(string)
			if !ok || strings.TrimSpace(b64Str) == "" {
				return nil, errors.New("screenshot response missing screenshot data")
			}
			if idx := strings.Index(b64Str, ";base64,"); idx >= 0 {
				b64Str = b64Str[idx+8:]
			}
			imgBytes, err := base64.StdEncoding.DecodeString(b64Str)
			if err != nil {
				return nil, fmt.Errorf("decode screenshot base64: %w", err)
			}
			if err := os.WriteFile(outputPath, imgBytes, 0644); err != nil {
				return nil, fmt.Errorf("write screenshot to %s: %w", outputPath, err)
			}
			delete(snapMap, "screenshot")
			snapMap["saved_to"] = outputPath
			snapMap["size_bytes"] = len(imgBytes)
			return snapMap, nil
		},
	}

	browserVisualCheck := &commandDefinition{
		name: "visual-check",
		help: "Run multimodal UI visual regression QA on the active browser tab or local screenshot file(s)",
		options: []optionDefinition{
			{name: "image", flags: []string{"--image", "--image-path", "-i"}, metavar: "PATH", kind: kindString, help: "Optional local screenshot file path (comma-separated for up to 4 files)"},
			{name: "context", flags: []string{"--context", "-c"}, metavar: "CONTEXT", kind: kindString, help: "Description of the page or UI change being verified"},
			{name: "viewport", flags: []string{"--viewport", "--viewport-hint"}, metavar: "VIEWPORT", kind: kindString, help: "Optional viewport/theme hint (e.g. 'desktop 1440x900 dark')"},
			{name: "goal", flags: []string{"--goal", "--expected-goal"}, metavar: "GOAL", kind: kindString, help: "Optional expected visual goal to check"},
			{name: "session_key", flags: []string{"--session-key", "--key"}, metavar: "SESSION_KEY", kind: kindString, help: "Session key (default from caller)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if img, ok := values["image"].(string); ok && strings.TrimSpace(img) != "" {
				parts := strings.Split(img, ",")
				paths := make([]string, 0, len(parts))
				for _, p := range parts {
					if trimmed := strings.TrimSpace(p); trimmed != "" {
						paths = append(paths, trimmed)
					}
				}
				if len(paths) == 1 {
					payload["image_path"] = paths[0]
				} else if len(paths) > 1 {
					payload["image_paths"] = paths
				}
			}
			if ctxText, ok := values["context"].(string); ok && strings.TrimSpace(ctxText) != "" {
				payload["context"] = strings.TrimSpace(ctxText)
			}
			if vp, ok := values["viewport"].(string); ok && strings.TrimSpace(vp) != "" {
				payload["viewport_hint"] = strings.TrimSpace(vp)
			}
			if g, ok := values["goal"].(string); ok && strings.TrimSpace(g) != "" {
				payload["expected_goal"] = strings.TrimSpace(g)
			}
			if sKey, ok := values["session_key"].(string); ok && sKey != "" {
				payload["session_key"] = sKey
			}
			return "browser.visual_check", payload, nil
		},
	}

	browser := &commandDefinition{
		name: "browser",
		help: "Control browser",
		children: []*commandDefinition{
			browserEval,
			browserScreenshot,
			browserVisualCheck,
			browserOpen,
			browserSnapshot,
			browserClick,
			browserFill,
			browserPress,
			browserScroll,
			browserWait,
			browserTabs,
			browserDiagnostics,
			browserBack,
			browserForward,
			browserReload,
		},
	}

	botsList := simple("list", "List registered Specialist Bots", "bots.list")
	botsInvoke := &commandDefinition{
		name: "invoke",
		help: "Invoke a Specialist Bot in its workspace with a clean job session",
		options: []optionDefinition{
			{name: "bot", flags: []string{"--bot"}, metavar: "BOT", kind: kindString, required: true, help: "Target Bot id, slug, or name"},
			{name: "operation_id", flags: []string{"--operation-id"}, metavar: "OPERATION_ID", kind: kindString, required: true, help: "Unique operation ID"},
			{name: "title", flags: []string{"--title"}, metavar: "TITLE", kind: kindString, help: "Job session title"},
			{name: "prompt", flags: []string{"--prompt"}, metavar: "PROMPT", kind: kindString, help: "Task brief text"},
			{name: "prompt_file", flags: []string{"--prompt-file"}, metavar: "PROMPT_FILE", kind: kindString, help: "Read task brief from UTF-8 file"},
			{name: "attach", flags: []string{"--attach"}, metavar: "PATHS", kind: kindString, help: "Comma-separated file paths to copy into the Bot's inbox/<job-id>/"},
			{name: "agent_id", flags: []string{"--agent-id", "--agent"}, metavar: "AGENT_ID", kind: kindString, help: "Optional target agent ID override"},
			{name: "model", flags: []string{"--model"}, metavar: "MODEL", kind: kindString, help: "Optional model name override"},
			{name: "provider", flags: []string{"--provider"}, metavar: "PROVIDER", kind: kindString, help: "Optional model provider override"},
			{name: "effort", flags: []string{"--effort"}, metavar: "EFFORT", kind: kindString, help: "Optional reasoning effort level"},
		},
		capability: func(values map[string]any, config Config) (string, map[string]any, error) {
			promptText, err := resolvePrompt(values, config)
			if err != nil {
				return "", nil, err
			}
			if strings.TrimSpace(promptText) == "" {
				return "", nil, errors.New("either --prompt or --prompt-file is required")
			}
			opID, _ := values["operation_id"].(string)
			if containsWhitespace(opID) {
				return "", nil, fmt.Errorf("operation_id contains illegal whitespace: %q", opID)
			}
			botRef, _ := values["bot"].(string)
			payload := map[string]any{
				"bot":          strings.TrimSpace(botRef),
				"operation_id": opID,
				"prompt":       promptText,
			}
			for _, key := range []string{"title", "agent_id", "model", "provider", "effort"} {
				if value, ok := values[key]; ok {
					if str, ok := value.(string); ok && strings.TrimSpace(str) != "" {
						payload[key] = strings.TrimSpace(str)
					}
				}
			}
			if rawAttach, ok := values["attach"].(string); ok && strings.TrimSpace(rawAttach) != "" {
				var paths []string
				for _, part := range strings.Split(rawAttach, ",") {
					if trimmed := strings.TrimSpace(part); trimmed != "" {
						paths = append(paths, trimmed)
					}
				}
				if len(paths) > 0 {
					payload["attach_paths"] = paths
				}
			}
			return "bots.invoke", payload, nil
		},
	}

	botsCmd := &commandDefinition{
		name: "bots",
		help: "Discover and invoke Specialist Bots",
		children: []*commandDefinition{
			botsList,
			botsInvoke,
		},
	}

	scheduleSpecOptions := []optionDefinition{
		{name: "name", flags: []string{"--name"}, metavar: "NAME", kind: kindString, help: "Human-readable schedule name"},
		{name: "prompt", flags: []string{"--prompt"}, metavar: "PROMPT", kind: kindString, help: "Prompt sent to this session when triggered"},
		{name: "prompt_file", flags: []string{"--prompt-file"}, metavar: "PROMPT_FILE", kind: kindString, help: "Read prompt from UTF-8 file"},
		{name: "kind", flags: []string{"--kind"}, metavar: "KIND", kind: kindString, help: "Schedule kind: once, interval, daily, weekly, or cron"},
		{name: "in", flags: []string{"--in"}, metavar: "DURATION", kind: kindString, help: "One-shot relative delay (e.g. 30s, 10m, 2h, 1d)"},
		{name: "run_at", flags: []string{"--run-at"}, metavar: "RFC3339", kind: kindString, help: "One-shot RFC3339 timestamp (e.g. 2026-11-26T18:00:00+08:00)"},
		{name: "interval", flags: []string{"--interval"}, metavar: "MINUTES", kind: kindInteger, help: "Interval in minutes (1..43200)"},
		{name: "daily", flags: []string{"--daily"}, metavar: "HH:MM", kind: kindString, help: "Daily 24-hour time (e.g. 09:00)"},
		{name: "weekly", flags: []string{"--weekly"}, metavar: "HH:MM", kind: kindString, help: "Weekly 24-hour time (use with --weekdays)"},
		{name: "weekdays", flags: []string{"--weekdays"}, metavar: "DAYS", kind: kindString, help: "Weekdays (e.g. mon-fri, weekdays, weekend, 1,3,5, or bitmask 62)"},
		{name: "cron", flags: []string{"--cron"}, metavar: "EXPR", kind: kindString, help: "5-field cron expression (minute hour day month weekday)"},
		{name: "timezone", flags: []string{"--timezone"}, metavar: "TZ", kind: kindString, help: "IANA timezone (e.g. Asia/Shanghai) or Local"},
		{name: "when_busy", flags: []string{"--when-busy"}, metavar: "POLICY", kind: kindString, help: "Behavior when session is busy: skip (default) or queue"},
		{name: "misfire_policy", flags: []string{"--misfire-policy"}, metavar: "POLICY", kind: kindString, help: "Misfire policy: grace_once (default), skip, or run_once"},
		{name: "misfire_grace_sec", flags: []string{"--misfire-grace-sec"}, metavar: "SECONDS", kind: kindInteger, help: "Grace window seconds for grace_once"},
		{name: "enabled", flags: []string{"--enabled"}, metavar: "BOOL", kind: kindString, help: "Whether schedule is enabled (true or false)"},
	}

	buildSchedulePayload := func(values map[string]any, config Config, requirePrompt bool) (map[string]any, error) {
		payload := map[string]any{}
		promptText, err := resolvePrompt(values, config)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(promptText) != "" {
			payload["prompt"] = promptText
		} else if requirePrompt {
			return nil, errors.New("either --prompt or --prompt-file is required")
		}
		if name, ok := values["name"].(string); ok && strings.TrimSpace(name) != "" {
			payload["name"] = strings.TrimSpace(name)
		}
		if kind, ok := values["kind"].(string); ok && strings.TrimSpace(kind) != "" {
			payload["schedule_kind"] = strings.TrimSpace(kind)
		}
		if rawIn, ok := values["in"].(string); ok && strings.TrimSpace(rawIn) != "" {
			sec, parseErr := parseScheduleDelaySeconds(rawIn)
			if parseErr != nil {
				return nil, parseErr
			}
			payload["delay_seconds"] = sec
			if _, hasKind := payload["schedule_kind"]; !hasKind {
				payload["schedule_kind"] = "once"
			}
		}
		if runAt, ok := values["run_at"].(string); ok && strings.TrimSpace(runAt) != "" {
			payload["run_at"] = strings.TrimSpace(runAt)
			if _, hasKind := payload["schedule_kind"]; !hasKind {
				payload["schedule_kind"] = "once"
			}
		}
		if interval, ok := values["interval"].(int); ok {
			payload["interval_minutes"] = interval
			if _, hasKind := payload["schedule_kind"]; !hasKind {
				payload["schedule_kind"] = "interval"
			}
		}
		if daily, ok := values["daily"].(string); ok && strings.TrimSpace(daily) != "" {
			payload["daily_time"] = strings.TrimSpace(daily)
			if _, hasKind := payload["schedule_kind"]; !hasKind {
				payload["schedule_kind"] = "daily"
			}
		}
		if weekly, ok := values["weekly"].(string); ok && strings.TrimSpace(weekly) != "" {
			payload["daily_time"] = strings.TrimSpace(weekly)
			if _, hasKind := payload["schedule_kind"]; !hasKind {
				payload["schedule_kind"] = "weekly"
			}
		}
		if weekdays, ok := values["weekdays"].(string); ok && strings.TrimSpace(weekdays) != "" {
			payload["weekdays"] = strings.TrimSpace(weekdays)
			if _, hasKind := payload["schedule_kind"]; !hasKind {
				payload["schedule_kind"] = "weekly"
			}
		}
		if cronExpr, ok := values["cron"].(string); ok && strings.TrimSpace(cronExpr) != "" {
			payload["cron_expr"] = strings.TrimSpace(cronExpr)
			if _, hasKind := payload["schedule_kind"]; !hasKind {
				payload["schedule_kind"] = "cron"
			}
		}
		for _, field := range []string{"timezone", "when_busy", "misfire_policy"} {
			if str, ok := values[field].(string); ok && strings.TrimSpace(str) != "" {
				payload[field] = strings.TrimSpace(str)
			}
		}
		if grace, ok := values["misfire_grace_sec"].(int); ok {
			payload["misfire_grace_sec"] = grace
		}
		if rawEnabled, ok := values["enabled"].(string); ok && strings.TrimSpace(rawEnabled) != "" {
			enabledBool, boolErr := strconv.ParseBool(strings.TrimSpace(rawEnabled))
			if boolErr != nil {
				return nil, fmt.Errorf("invalid --enabled value %q (must be true or false)", rawEnabled)
			}
			payload["enabled"] = enabledBool
		}
		return payload, nil
	}

	schedulesList := simple("list", "List scheduled tasks bound to the current session", "schedules.list")
	schedulesCreate := &commandDefinition{
		name:    "create",
		help:    "Create a persistent scheduled task bound to the current session",
		options: scheduleSpecOptions,
		capability: func(values map[string]any, config Config) (string, map[string]any, error) {
			payload, err := buildSchedulePayload(values, config, true)
			if err != nil {
				return "", nil, err
			}
			return "schedules.create", payload, nil
		},
	}
	updateOptions := append([]optionDefinition{
		{name: "id", flags: []string{"--id"}, metavar: "SCHEDULE_ID", kind: kindString, required: true, help: "Schedule ID to update"},
	}, scheduleSpecOptions...)
	schedulesUpdate := &commandDefinition{
		name:    "update",
		help:    "Update, pause, or resume a scheduled task bound to the current session",
		options: updateOptions,
		capability: func(values map[string]any, config Config) (string, map[string]any, error) {
			payload, err := buildSchedulePayload(values, config, false)
			if err != nil {
				return "", nil, err
			}
			id, _ := values["id"].(string)
			payload["id"] = strings.TrimSpace(id)
			return "schedules.update", payload, nil
		},
	}
	schedulesDelete := &commandDefinition{
		name: "delete",
		help: "Delete a scheduled task bound to the current session",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id"}, metavar: "SCHEDULE_ID", kind: kindString, required: true, help: "Schedule ID to delete"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			id, _ := values["id"].(string)
			return "schedules.delete", map[string]any{"id": strings.TrimSpace(id)}, nil
		},
	}
	schedulesCmd := &commandDefinition{
		name: "schedules",
		help: "Manage persistent scheduled tasks bound to the current session",
		children: []*commandDefinition{
			schedulesList,
			schedulesCreate,
			schedulesUpdate,
			schedulesDelete,
		},
	}

	todosList := &commandDefinition{
		name: "list",
		help: "List personal todos (and optionally meeting action items) in Astrorder's Action Inbox",
		options: []optionDefinition{
			{name: "status", flags: []string{"--status"}, metavar: "STATUS", kind: kindString, help: "Filter by status (all, open, done)"},
			{name: "priority", flags: []string{"--priority"}, metavar: "PRIORITY", kind: kindString, help: "Filter by priority (high, medium, low)"},
			{name: "owner", flags: []string{"--owner"}, metavar: "OWNER", kind: kindString, help: "Filter by owner/assignee substring"},
			{name: "project", flags: []string{"--project", "--project-key"}, metavar: "PROJECT", kind: kindString, help: "Filter by project/category substring"},
			{name: "query", flags: []string{"--query", "-q"}, metavar: "QUERY", kind: kindString, help: "Keyword filter across text, note, owner, project, and meeting title"},
			{name: "include_meetings", flags: []string{"--include-meetings"}, kind: kindBool, help: "Merge meeting action items (录音待办) with source=meeting and meeting_id"},
			{name: "source", flags: []string{"--source"}, metavar: "SOURCE", kind: kindString, help: "Filter by source: personal (default), meeting, or all"},
			{name: "meeting_id", flags: []string{"--meeting-id"}, metavar: "MEETING_ID", kind: kindString, help: "Filter action items belonging to a specific meeting ID"},
			{name: "limit", flags: []string{"--limit"}, metavar: "LIMIT", kind: kindInteger, help: "Maximum items to return (default 100, max 500)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if s, ok := values["status"].(string); ok && strings.TrimSpace(s) != "" {
				payload["status"] = strings.TrimSpace(s)
			}
			if p, ok := values["priority"].(string); ok && strings.TrimSpace(p) != "" {
				payload["priority"] = strings.TrimSpace(p)
			}
			if o, ok := values["owner"].(string); ok && strings.TrimSpace(o) != "" {
				payload["owner"] = strings.TrimSpace(o)
			}
			if proj, ok := values["project"].(string); ok && strings.TrimSpace(proj) != "" {
				payload["project_key"] = strings.TrimSpace(proj)
			}
			if q, ok := values["query"].(string); ok && strings.TrimSpace(q) != "" {
				payload["query"] = strings.TrimSpace(q)
			}
			if inc, ok := values["include_meetings"].(bool); ok && inc {
				payload["include_meetings"] = true
			}
			if src, ok := values["source"].(string); ok && strings.TrimSpace(src) != "" {
				payload["source"] = strings.TrimSpace(src)
			}
			if mid, ok := values["meeting_id"].(string); ok && strings.TrimSpace(mid) != "" {
				payload["meeting_id"] = strings.TrimSpace(mid)
			}
			if limit, ok := values["limit"].(int); ok && limit > 0 {
				payload["limit"] = limit
			}
			return "todos.list", payload, nil
		},
	}

	todosCreate := &commandDefinition{
		name: "create",
		help: "Silently create a personal todo in Astrorder's Action Inbox",
		options: []optionDefinition{
			{name: "text", flags: []string{"--text", "--title"}, metavar: "TEXT", kind: kindString, required: true, help: "Todo content/title"},
			{name: "priority", flags: []string{"--priority"}, metavar: "PRIORITY", kind: kindString, help: "Priority: high, medium (default), or low"},
			{name: "due", flags: []string{"--due", "--due-date"}, metavar: "YYYY-MM-DD", kind: kindString, help: "Optional due date (e.g. 2026-12-11)"},
			{name: "owner", flags: []string{"--owner"}, metavar: "OWNER", kind: kindString, help: "Optional owner/assignee"},
			{name: "project", flags: []string{"--project", "--project-key"}, metavar: "PROJECT", kind: kindString, help: "Optional project or category tag"},
			{name: "note", flags: []string{"--note"}, metavar: "NOTE", kind: kindString, help: "Optional extra notes or context"},
			{name: "linked_session", flags: []string{"--linked-session", "--session-key"}, metavar: "SESSION_KEY", kind: kindString, help: "Optional linked Astrorder session key (agent_id::session_id)"},
			{name: "source_path", flags: []string{"--source-path", "--file"}, metavar: "PATH", kind: kindString, help: "Optional local/workspace document path for sidecar preview"},
			{name: "reminder_at", flags: []string{"--reminder-at"}, metavar: "RFC3339", kind: kindString, help: "Optional RFC3339 due reminder timestamp (e.g. 2026-12-11T09:30:00+08:00)"},
			{name: "reminder_channel", flags: []string{"--reminder-channel"}, metavar: "CHANNEL", kind: kindString, help: "Optional IM reminder channel override (wechat, dingtalk, telegram, or none)"},
			{name: "reminder_target", flags: []string{"--reminder-target"}, metavar: "TARGET", kind: kindString, help: "Optional IM reminder recipient override"},
			{name: "recurrence", flags: []string{"--recurrence"}, metavar: "RULE", kind: kindString, help: "Optional recurrence rule (daily, weekdays, weekly:mon, weekly:fri, monthly:15)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			text := strings.TrimSpace(values["text"].(string))
			if text == "" {
				return "", nil, errors.New("--text must not be empty")
			}
			payload := map[string]any{
				"text": text,
			}
			if p, ok := values["priority"].(string); ok && strings.TrimSpace(p) != "" {
				payload["priority"] = strings.TrimSpace(p)
			}
			if d, ok := values["due"].(string); ok && strings.TrimSpace(d) != "" {
				payload["due_date"] = strings.TrimSpace(d)
			}
			if o, ok := values["owner"].(string); ok && strings.TrimSpace(o) != "" {
				payload["owner"] = strings.TrimSpace(o)
			}
			if proj, ok := values["project"].(string); ok && strings.TrimSpace(proj) != "" {
				payload["project_key"] = strings.TrimSpace(proj)
			}
			if n, ok := values["note"].(string); ok && strings.TrimSpace(n) != "" {
				payload["note"] = strings.TrimSpace(n)
			}
			if ls, ok := values["linked_session"].(string); ok && strings.TrimSpace(ls) != "" {
				payload["linked_session_key"] = strings.TrimSpace(ls)
			}
			if sp, ok := values["source_path"].(string); ok && strings.TrimSpace(sp) != "" {
				payload["source_path"] = strings.TrimSpace(sp)
			}
			if ra, ok := values["reminder_at"].(string); ok && strings.TrimSpace(ra) != "" {
				payload["reminder_at"] = strings.TrimSpace(ra)
			}
			if rc, ok := values["reminder_channel"].(string); ok && strings.TrimSpace(rc) != "" {
				payload["reminder_channel"] = strings.TrimSpace(rc)
			}
			if rt, ok := values["reminder_target"].(string); ok && strings.TrimSpace(rt) != "" {
				payload["reminder_target"] = strings.TrimSpace(rt)
			}
			if rec, ok := values["recurrence"].(string); ok && strings.TrimSpace(rec) != "" {
				payload["recurrence"] = strings.TrimSpace(rec)
			}
			return "todos.create", payload, nil
		},
	}

	todosUpdate := &commandDefinition{
		name: "update",
		help: "Silently update a personal todo or meeting action item (edit fields or mark open/done)",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id"}, metavar: "TODO_ID", kind: kindString, required: true, help: "Todo or meeting action item ID to update"},
			{name: "meeting_id", flags: []string{"--meeting-id"}, metavar: "MEETING_ID", kind: kindString, help: "Optional meeting ID when updating a meeting action item"},
			{name: "source", flags: []string{"--source"}, metavar: "SOURCE", kind: kindString, help: "Optional explicit source (personal | meeting)"},
			{name: "text", flags: []string{"--text", "--title"}, metavar: "TEXT", kind: kindString, help: "Updated todo content"},
			{name: "status", flags: []string{"--status"}, metavar: "STATUS", kind: kindString, help: "Updated status: open or done"},
			{name: "priority", flags: []string{"--priority"}, metavar: "PRIORITY", kind: kindString, help: "Updated priority: high, medium, or low"},
			{name: "due", flags: []string{"--due", "--due-date"}, metavar: "YYYY-MM-DD", kind: kindString, help: "Updated due date (empty string clears)"},
			{name: "owner", flags: []string{"--owner"}, metavar: "OWNER", kind: kindString, help: "Updated owner (empty string clears)"},
			{name: "project", flags: []string{"--project", "--project-key"}, metavar: "PROJECT", kind: kindString, help: "Updated project tag (empty string clears)"},
			{name: "note", flags: []string{"--note"}, metavar: "NOTE", kind: kindString, help: "Updated notes (empty string clears)"},
			{name: "linked_session", flags: []string{"--linked-session", "--session-key"}, metavar: "SESSION_KEY", kind: kindString, help: "Updated linked session key (empty string clears)"},
			{name: "source_path", flags: []string{"--source-path", "--file"}, metavar: "PATH", kind: kindString, help: "Updated document path (empty string clears)"},
			{name: "reminder_at", flags: []string{"--reminder-at"}, metavar: "RFC3339", kind: kindString, help: "Updated RFC3339 reminder timestamp (empty string clears)"},
			{name: "reminder_channel", flags: []string{"--reminder-channel"}, metavar: "CHANNEL", kind: kindString, help: "Updated IM reminder channel override (empty string clears)"},
			{name: "reminder_target", flags: []string{"--reminder-target"}, metavar: "TARGET", kind: kindString, help: "Updated IM reminder recipient override (empty string clears)"},
			{name: "recurrence", flags: []string{"--recurrence"}, metavar: "RULE", kind: kindString, help: "Updated recurrence rule (empty string clears)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			id := strings.TrimSpace(values["id"].(string))
			if id == "" {
				return "", nil, errors.New("--id must not be empty")
			}
			payload := map[string]any{
				"id": id,
			}
			if raw, present := values["meeting_id"]; present && strings.TrimSpace(raw.(string)) != "" {
				payload["meeting_id"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["source"]; present && strings.TrimSpace(raw.(string)) != "" {
				payload["source"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["text"]; present {
				payload["text"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["status"]; present {
				payload["status"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["priority"]; present {
				payload["priority"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["due"]; present {
				payload["due_date"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["owner"]; present {
				payload["owner"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["project"]; present {
				payload["project_key"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["note"]; present {
				payload["note"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["linked_session"]; present {
				payload["linked_session_key"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["source_path"]; present {
				payload["source_path"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["reminder_at"]; present {
				payload["reminder_at"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["reminder_channel"]; present {
				payload["reminder_channel"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["reminder_target"]; present {
				payload["reminder_target"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["recurrence"]; present {
				payload["recurrence"] = strings.TrimSpace(raw.(string))
			}
			return "todos.update", payload, nil
		},
	}

	todosDone := &commandDefinition{
		name: "done",
		help: "Silently mark a personal todo or meeting action item as done",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id"}, metavar: "TODO_ID", kind: kindString, required: true, help: "Todo or meeting action item ID to mark as done"},
			{name: "meeting_id", flags: []string{"--meeting-id"}, metavar: "MEETING_ID", kind: kindString, help: "Optional meeting ID when targeting a meeting action item"},
			{name: "source", flags: []string{"--source"}, metavar: "SOURCE", kind: kindString, help: "Optional explicit source (personal | meeting)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			id := strings.TrimSpace(values["id"].(string))
			if id == "" {
				return "", nil, errors.New("--id must not be empty")
			}
			payload := map[string]any{
				"id":     id,
				"status": "done",
			}
			if mid, ok := values["meeting_id"].(string); ok && strings.TrimSpace(mid) != "" {
				payload["meeting_id"] = strings.TrimSpace(mid)
			}
			if src, ok := values["source"].(string); ok && strings.TrimSpace(src) != "" {
				payload["source"] = strings.TrimSpace(src)
			}
			return "todos.update", payload, nil
		},
	}

	todosDelete := &commandDefinition{
		name: "delete",
		help: "Silently delete a personal todo or meeting action item",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id"}, metavar: "TODO_ID", kind: kindString, required: true, help: "Todo or meeting action item ID to delete"},
			{name: "meeting_id", flags: []string{"--meeting-id"}, metavar: "MEETING_ID", kind: kindString, help: "Optional meeting ID when targeting a meeting action item"},
			{name: "source", flags: []string{"--source"}, metavar: "SOURCE", kind: kindString, help: "Optional explicit source (personal | meeting)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			id := strings.TrimSpace(values["id"].(string))
			if id == "" {
				return "", nil, errors.New("--id must not be empty")
			}
			payload := map[string]any{"id": id}
			if mid, ok := values["meeting_id"].(string); ok && strings.TrimSpace(mid) != "" {
				payload["meeting_id"] = strings.TrimSpace(mid)
			}
			if src, ok := values["source"].(string); ok && strings.TrimSpace(src) != "" {
				payload["source"] = strings.TrimSpace(src)
			}
			return "todos.delete", payload, nil
		},
	}

	todosFeedback := &commandDefinition{
		name: "feedback",
		help: "Record decision calibration feedback (accepted | fix_in_execution | out_of_scope) on a personal todo or meeting action item",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id"}, metavar: "TODO_ID", kind: kindString, required: true, help: "Todo or meeting action item ID to calibrate"},
			{name: "meeting_id", flags: []string{"--meeting-id"}, metavar: "MEETING_ID", kind: kindString, help: "Optional meeting ID when targeting a meeting action item"},
			{name: "source", flags: []string{"--source"}, metavar: "SOURCE", kind: kindString, help: "Optional explicit source (personal | meeting)"},
			{name: "decision", flags: []string{"--decision"}, metavar: "DECISION", kind: kindString, required: true, help: "Calibration decision: accepted | fix_in_execution | out_of_scope"},
			{name: "reason", flags: []string{"--reason", "--note"}, metavar: "REASON", kind: kindString, help: "Optional concise calibration rationale/note"},
			{name: "target_session", flags: []string{"--target-session-key"}, metavar: "SESSION_KEY", kind: kindString, help: "Optional override session key for silent calibration push"},
			{name: "no_notify", flags: []string{"--no-notify"}, kind: kindBool, help: "Do not silently notify the default command-center session"},
			{name: "no_effect", flags: []string{"--no-effect"}, kind: kindBool, help: "Record feedback only without changing todo priority or status"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			id := strings.TrimSpace(values["id"].(string))
			decision := strings.TrimSpace(values["decision"].(string))
			if id == "" {
				return "", nil, errors.New("--id must not be empty")
			}
			if decision == "" {
				return "", nil, errors.New("--decision must not be empty")
			}
			payload := map[string]any{
				"id":       id,
				"decision": decision,
			}
			if mid, ok := values["meeting_id"].(string); ok && strings.TrimSpace(mid) != "" {
				payload["meeting_id"] = strings.TrimSpace(mid)
			}
			if src, ok := values["source"].(string); ok && strings.TrimSpace(src) != "" {
				payload["source"] = strings.TrimSpace(src)
			}
			if r, ok := values["reason"].(string); ok && strings.TrimSpace(r) != "" {
				payload["reason"] = strings.TrimSpace(r)
			}
			if ts, ok := values["target_session"].(string); ok && strings.TrimSpace(ts) != "" {
				payload["target_session_key"] = strings.TrimSpace(ts)
			}
			if b, ok := values["no_notify"].(bool); ok && b {
				payload["notify_hub"] = false
			}
			if b, ok := values["no_effect"].(bool); ok && b {
				payload["apply_todo_effect"] = false
			}
			return "todos.feedback", payload, nil
		},
	}

	todosFeedbackList := &commandDefinition{
		name: "feedbacks",
		help: "List persisted personal todo decision calibration feedback history",
		options: []optionDefinition{
			{name: "todo_id", flags: []string{"--todo-id", "--id"}, metavar: "TODO_ID", kind: kindString, help: "Filter by todo ID"},
			{name: "decision", flags: []string{"--decision"}, metavar: "DECISION", kind: kindString, help: "Filter by decision: accepted | fix_in_execution | out_of_scope"},
			{name: "limit", flags: []string{"--limit"}, metavar: "LIMIT", kind: kindInteger, help: "Maximum records to return (default 50)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if id, ok := values["todo_id"].(string); ok && strings.TrimSpace(id) != "" {
				payload["todo_id"] = strings.TrimSpace(id)
			}
			if dec, ok := values["decision"].(string); ok && strings.TrimSpace(dec) != "" {
				payload["decision"] = strings.TrimSpace(dec)
			}
			if limit, ok := values["limit"].(int); ok && limit > 0 {
				payload["limit"] = limit
			}
			return "todos.feedback.list", payload, nil
		},
	}

	todosCmd := &commandDefinition{
		name: "todos",
		help: "Manage personal and meeting todos in Astrorder's Action Inbox (list, create, update, done, delete, feedback, feedbacks)",
		children: []*commandDefinition{
			todosList,
			todosCreate,
			todosUpdate,
			todosDone,
			todosDelete,
			todosFeedback,
			todosFeedbackList,
		},
	}

	meetingsList := &commandDefinition{
		name: "list",
		help: "List recorded meeting minutes with summary and action item counts",
		options: []optionDefinition{
			{name: "status", flags: []string{"--status"}, metavar: "STATUS", kind: kindString, help: "Filter by status: all (default), open_actions, or completed"},
			{name: "project", flags: []string{"--project", "--project-key"}, metavar: "PROJECT", kind: kindString, help: "Filter by project substring"},
			{name: "query", flags: []string{"--query", "-q"}, metavar: "QUERY", kind: kindString, help: "Keyword filter across title, summary, project, and participants"},
			{name: "limit", flags: []string{"--limit"}, metavar: "LIMIT", kind: kindInteger, help: "Maximum meetings to return (default 50, max 200)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if s, ok := values["status"].(string); ok && strings.TrimSpace(s) != "" {
				payload["status"] = strings.TrimSpace(s)
			}
			if proj, ok := values["project"].(string); ok && strings.TrimSpace(proj) != "" {
				payload["project_key"] = strings.TrimSpace(proj)
			}
			if q, ok := values["query"].(string); ok && strings.TrimSpace(q) != "" {
				payload["query"] = strings.TrimSpace(q)
			}
			if limit, ok := values["limit"].(int); ok && limit > 0 {
				payload["limit"] = limit
			}
			return "meetings.list", payload, nil
		},
	}

	meetingsGet := &commandDefinition{
		name: "get",
		help: "Read a meeting's full structured minutes, summary, optional transcript, and all action items",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id", "--meeting-id"}, metavar: "MEETING_ID", kind: kindString, required: true, help: "Meeting ID (from meetings list)"},
			{name: "no_transcript", flags: []string{"--no-transcript"}, kind: kindBool, help: "Omit raw transcript and segments for leaner output"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			id := strings.TrimSpace(values["id"].(string))
			if id == "" {
				return "", nil, errors.New("--id must not be empty")
			}
			payload := map[string]any{"id": id}
			if b, ok := values["no_transcript"].(bool); ok && b {
				payload["include_transcript"] = false
			}
			return "meetings.get", payload, nil
		},
	}

	meetingActionsList := &commandDefinition{
		name: "list",
		help: "List meeting action items (录音待办) across all meetings or a single meeting",
		options: []optionDefinition{
			{name: "meeting_id", flags: []string{"--meeting-id"}, metavar: "MEETING_ID", kind: kindString, help: "Filter by meeting ID"},
			{name: "status", flags: []string{"--status"}, metavar: "STATUS", kind: kindString, help: "Filter by status (all, open, done)"},
			{name: "priority", flags: []string{"--priority"}, metavar: "PRIORITY", kind: kindString, help: "Filter by priority (high, medium, low)"},
			{name: "owner", flags: []string{"--owner"}, metavar: "OWNER", kind: kindString, help: "Filter by owner substring"},
			{name: "project", flags: []string{"--project", "--project-key"}, metavar: "PROJECT", kind: kindString, help: "Filter by project substring"},
			{name: "query", flags: []string{"--query", "-q"}, metavar: "QUERY", kind: kindString, help: "Keyword filter across text, note, owner, project, and meeting title"},
			{name: "limit", flags: []string{"--limit"}, metavar: "LIMIT", kind: kindInteger, help: "Maximum items to return (default 100, max 500)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if mid, ok := values["meeting_id"].(string); ok && strings.TrimSpace(mid) != "" {
				payload["meeting_id"] = strings.TrimSpace(mid)
			}
			if s, ok := values["status"].(string); ok && strings.TrimSpace(s) != "" {
				payload["status"] = strings.TrimSpace(s)
			}
			if p, ok := values["priority"].(string); ok && strings.TrimSpace(p) != "" {
				payload["priority"] = strings.TrimSpace(p)
			}
			if o, ok := values["owner"].(string); ok && strings.TrimSpace(o) != "" {
				payload["owner"] = strings.TrimSpace(o)
			}
			if proj, ok := values["project"].(string); ok && strings.TrimSpace(proj) != "" {
				payload["project_key"] = strings.TrimSpace(proj)
			}
			if q, ok := values["query"].(string); ok && strings.TrimSpace(q) != "" {
				payload["query"] = strings.TrimSpace(q)
			}
			if limit, ok := values["limit"].(int); ok && limit > 0 {
				payload["limit"] = limit
			}
			return "meetings.action_items.list", payload, nil
		},
	}

	meetingActionsUpdate := &commandDefinition{
		name: "update",
		help: "Silently update a meeting action item (edit fields or mark open/done)",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id", "--item-id"}, metavar: "ITEM_ID", kind: kindString, required: true, help: "Meeting action item ID"},
			{name: "meeting_id", flags: []string{"--meeting-id"}, metavar: "MEETING_ID", kind: kindString, help: "Optional meeting ID"},
			{name: "text", flags: []string{"--text", "--title"}, metavar: "TEXT", kind: kindString, help: "Updated action item text"},
			{name: "status", flags: []string{"--status"}, metavar: "STATUS", kind: kindString, help: "Updated status: open or done"},
			{name: "priority", flags: []string{"--priority"}, metavar: "PRIORITY", kind: kindString, help: "Updated priority: high, medium, or low"},
			{name: "owner", flags: []string{"--owner"}, metavar: "OWNER", kind: kindString, help: "Updated owner (empty string clears)"},
			{name: "due", flags: []string{"--due", "--due-date"}, metavar: "YYYY-MM-DD", kind: kindString, help: "Updated due date (empty string clears)"},
			{name: "project", flags: []string{"--project", "--project-key"}, metavar: "PROJECT", kind: kindString, help: "Updated project tag (empty string clears)"},
			{name: "note", flags: []string{"--note"}, metavar: "NOTE", kind: kindString, help: "Updated notes (empty string clears)"},
			{name: "linked_session", flags: []string{"--linked-session", "--session-key"}, metavar: "SESSION_KEY", kind: kindString, help: "Updated linked session key (empty string clears)"},
			{name: "source_path", flags: []string{"--source-path", "--file"}, metavar: "PATH", kind: kindString, help: "Updated document path (empty string clears)"},
			{name: "reminder_at", flags: []string{"--reminder-at"}, metavar: "RFC3339", kind: kindString, help: "Updated RFC3339 reminder timestamp (empty string clears)"},
			{name: "reminder_channel", flags: []string{"--reminder-channel"}, metavar: "CHANNEL", kind: kindString, help: "Updated IM reminder channel override (empty string clears)"},
			{name: "reminder_target", flags: []string{"--reminder-target"}, metavar: "TARGET", kind: kindString, help: "Updated IM reminder recipient override (empty string clears)"},
			{name: "recurrence", flags: []string{"--recurrence"}, metavar: "RULE", kind: kindString, help: "Updated recurrence rule (empty string clears)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			id := strings.TrimSpace(values["id"].(string))
			if id == "" {
				return "", nil, errors.New("--id must not be empty")
			}
			payload := map[string]any{"id": id}
			if raw, present := values["meeting_id"]; present && strings.TrimSpace(raw.(string)) != "" {
				payload["meeting_id"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["text"]; present {
				payload["text"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["status"]; present {
				payload["status"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["priority"]; present {
				payload["priority"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["owner"]; present {
				payload["owner"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["due"]; present {
				payload["due_date"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["project"]; present {
				payload["project_key"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["note"]; present {
				payload["note"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["linked_session"]; present {
				payload["linked_session_key"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["source_path"]; present {
				payload["source_path"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["reminder_at"]; present {
				payload["reminder_at"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["reminder_channel"]; present {
				payload["reminder_channel"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["reminder_target"]; present {
				payload["reminder_target"] = strings.TrimSpace(raw.(string))
			}
			if raw, present := values["recurrence"]; present {
				payload["recurrence"] = strings.TrimSpace(raw.(string))
			}
			return "meetings.action_items.update", payload, nil
		},
	}

	meetingActionsDone := &commandDefinition{
		name: "done",
		help: "Silently mark a meeting action item as done",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id", "--item-id"}, metavar: "ITEM_ID", kind: kindString, required: true, help: "Meeting action item ID"},
			{name: "meeting_id", flags: []string{"--meeting-id"}, metavar: "MEETING_ID", kind: kindString, help: "Optional meeting ID"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			id := strings.TrimSpace(values["id"].(string))
			if id == "" {
				return "", nil, errors.New("--id must not be empty")
			}
			payload := map[string]any{"id": id, "status": "done"}
			if mid, ok := values["meeting_id"].(string); ok && strings.TrimSpace(mid) != "" {
				payload["meeting_id"] = strings.TrimSpace(mid)
			}
			return "meetings.action_items.update", payload, nil
		},
	}

	meetingActionsDelete := &commandDefinition{
		name: "delete",
		help: "Silently delete a meeting action item (录音待办)",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id", "--item-id"}, metavar: "ITEM_ID", kind: kindString, required: true, help: "Meeting action item ID to delete"},
			{name: "meeting_id", flags: []string{"--meeting-id"}, metavar: "MEETING_ID", kind: kindString, help: "Optional meeting ID"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			id := strings.TrimSpace(values["id"].(string))
			if id == "" {
				return "", nil, errors.New("--id must not be empty")
			}
			payload := map[string]any{"id": id}
			if mid, ok := values["meeting_id"].(string); ok && strings.TrimSpace(mid) != "" {
				payload["meeting_id"] = strings.TrimSpace(mid)
			}
			return "meetings.action_items.delete", payload, nil
		},
	}

	meetingActionsFeedback := &commandDefinition{
		name: "feedback",
		help: "Record decision calibration feedback (accepted | fix_in_execution | out_of_scope) on a meeting action item",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id", "--item-id"}, metavar: "ITEM_ID", kind: kindString, required: true, help: "Meeting action item ID"},
			{name: "meeting_id", flags: []string{"--meeting-id"}, metavar: "MEETING_ID", kind: kindString, help: "Optional meeting ID"},
			{name: "decision", flags: []string{"--decision"}, metavar: "DECISION", kind: kindString, required: true, help: "Calibration decision: accepted | fix_in_execution | out_of_scope"},
			{name: "reason", flags: []string{"--reason", "--note"}, metavar: "REASON", kind: kindString, help: "Optional concise calibration rationale/note"},
			{name: "target_session", flags: []string{"--target-session-key"}, metavar: "SESSION_KEY", kind: kindString, help: "Optional override session key for silent calibration push"},
			{name: "no_notify", flags: []string{"--no-notify"}, kind: kindBool, help: "Do not silently notify the default command-center session"},
			{name: "no_effect", flags: []string{"--no-effect"}, kind: kindBool, help: "Record feedback only without changing item priority or status"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			id := strings.TrimSpace(values["id"].(string))
			decision := strings.TrimSpace(values["decision"].(string))
			if id == "" {
				return "", nil, errors.New("--id must not be empty")
			}
			if decision == "" {
				return "", nil, errors.New("--decision must not be empty")
			}
			payload := map[string]any{
				"id":       id,
				"decision": decision,
			}
			if mid, ok := values["meeting_id"].(string); ok && strings.TrimSpace(mid) != "" {
				payload["meeting_id"] = strings.TrimSpace(mid)
			}
			if r, ok := values["reason"].(string); ok && strings.TrimSpace(r) != "" {
				payload["reason"] = strings.TrimSpace(r)
			}
			if ts, ok := values["target_session"].(string); ok && strings.TrimSpace(ts) != "" {
				payload["target_session_key"] = strings.TrimSpace(ts)
			}
			if b, ok := values["no_notify"].(bool); ok && b {
				payload["notify_hub"] = false
			}
			if b, ok := values["no_effect"].(bool); ok && b {
				payload["apply_todo_effect"] = false
			}
			return "meetings.action_items.feedback", payload, nil
		},
	}

	meetingActionsCmd := &commandDefinition{
		name: "action-items",
		help: "Manage meeting action items / 录音待办 (list, update, done, delete, feedback)",
		children: []*commandDefinition{
			meetingActionsList,
			meetingActionsUpdate,
			meetingActionsDone,
			meetingActionsDelete,
			meetingActionsFeedback,
		},
		capability: func(map[string]any, Config) (string, map[string]any, error) {
			return "meetings.action_items.list", map[string]any{}, nil
		},
	}

	meetingsCmd := &commandDefinition{
		name: "meetings",
		help: "Read recorded meeting minutes and manage meeting action items (list, get, action-items)",
		children: []*commandDefinition{
			meetingsList,
			meetingsGet,
			meetingActionsCmd,
		},
		capability: func(map[string]any, Config) (string, map[string]any, error) {
			return "meetings.list", map[string]any{}, nil
		},
	}

	gitlabTargetOptions := []optionDefinition{
		{name: "project", flags: []string{"--project"}, metavar: "PROJECT_PATH", kind: kindString, help: "GitLab project path override (e.g. group/repo)"},
		{name: "instance", flags: []string{"--instance"}, metavar: "INSTANCE", kind: kindString, help: "Configured GitLab instance ID or name"},
		{name: "workspace", flags: []string{"--workspace"}, metavar: "WORKSPACE", kind: kindString, help: "Workspace directory override (defaults to current session workspace)"},
	}

	gitlabPipelines := &commandDefinition{
		name: "pipelines",
		help: "List recent GitLab CI pipelines for the current workspace or project",
		options: append([]optionDefinition{
			{name: "ref", flags: []string{"--ref"}, metavar: "REF", kind: kindString, help: "Filter by git branch or tag"},
			{name: "sha", flags: []string{"--sha"}, metavar: "SHA", kind: kindString, help: "Filter by commit SHA"},
			{name: "limit", flags: []string{"--limit"}, metavar: "LIMIT", kind: kindInteger, help: "Maximum number of pipelines (default 10, max 30)"},
		}, gitlabTargetOptions...),
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			for _, k := range []string{"ref", "sha", "project", "workspace"} {
				if s, ok := values[k].(string); ok && strings.TrimSpace(s) != "" {
					payload[k] = strings.TrimSpace(s)
				}
			}
			if inst, ok := values["instance"].(string); ok && strings.TrimSpace(inst) != "" {
				payload["instance_id"] = strings.TrimSpace(inst)
			}
			if limit, ok := values["limit"].(int); ok && limit > 0 {
				payload["limit"] = limit
			}
			return "gitlab.pipelines", payload, nil
		},
	}

	gitlabStatus := &commandDefinition{
		name: "status",
		help: "Inspect detailed stages and jobs of a GitLab CI pipeline (defaults to latest)",
		options: append([]optionDefinition{
			{name: "pipeline_id", flags: []string{"--pipeline-id"}, metavar: "PIPELINE_ID", kind: kindInteger, help: "Pipeline ID (omit for latest matching HEAD/branch)"},
			{name: "ref", flags: []string{"--ref"}, metavar: "REF", kind: kindString, help: "Branch or tag filter when selecting latest pipeline"},
		}, gitlabTargetOptions...),
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if pid, ok := values["pipeline_id"].(int); ok && pid > 0 {
				payload["pipeline_id"] = pid
			}
			for _, k := range []string{"ref", "project", "workspace"} {
				if s, ok := values[k].(string); ok && strings.TrimSpace(s) != "" {
					payload[k] = strings.TrimSpace(s)
				}
			}
			if inst, ok := values["instance"].(string); ok && strings.TrimSpace(inst) != "" {
				payload["instance_id"] = strings.TrimSpace(inst)
			}
			return "gitlab.pipeline", payload, nil
		},
	}

	gitlabLog := &commandDefinition{
		name: "log",
		help: "Fetch ANSI-cleaned tail logs of a GitLab CI job",
		options: append([]optionDefinition{
			{name: "job_id", flags: []string{"--job-id"}, metavar: "JOB_ID", kind: kindInteger, required: true, help: "GitLab CI job ID"},
			{name: "tail", flags: []string{"--tail"}, metavar: "LINES", kind: kindInteger, help: "Trailing lines to return (default 200, max 1000)"},
		}, gitlabTargetOptions...),
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{
				"job_id": values["job_id"],
			}
			if tail, ok := values["tail"].(int); ok && tail > 0 {
				payload["tail"] = tail
			}
			for _, k := range []string{"project", "workspace"} {
				if s, ok := values[k].(string); ok && strings.TrimSpace(s) != "" {
					payload[k] = strings.TrimSpace(s)
				}
			}
			if inst, ok := values["instance"].(string); ok && strings.TrimSpace(inst) != "" {
				payload["instance_id"] = strings.TrimSpace(inst)
			}
			return "gitlab.job_log", payload, nil
		},
	}

	gitlabCmd := &commandDefinition{
		name: "gitlab",
		help: "Inspect GitLab CI pipelines, job stages, and job logs",
		children: []*commandDefinition{
			gitlabPipelines,
			gitlabStatus,
			gitlabLog,
		},
	}

	learningStatus := &commandDefinition{
		name: "status",
		help: "Inspect Learning Radar blind spots, due reviews, and weekly schedule",
		options: []optionDefinition{
			{name: "status", flags: []string{"--status"}, metavar: "STATUS", kind: kindString, help: "Filter topics by status (open, learning, review_due, mastered, snoozed, dismissed)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if s, ok := values["status"].(string); ok && strings.TrimSpace(s) != "" {
				payload["status"] = strings.TrimSpace(s)
			}
			return "learning.status", payload, nil
		},
	}

	learningIngest := &commandDefinition{
		name: "ingest",
		help: "Ingest structured blind-spot cards discovered by the Learning Mentor Bot",
		options: []optionDefinition{
			{name: "run_id", flags: []string{"--run-id"}, metavar: "RUN_ID", kind: kindString, help: "Scan run ID being completed"},
			{name: "file", flags: []string{"--file"}, metavar: "JSON_FILE", kind: kindString, required: true, help: "UTF-8 JSON file containing {summary, topics: [...]}"},
		},
		capability: func(values map[string]any, config Config) (string, map[string]any, error) {
			filePath, _ := values["file"].(string)
			payload, err := readInputFile(filePath, config)
			if err != nil {
				return "", nil, err
			}
			if runID, ok := values["run_id"].(string); ok && strings.TrimSpace(runID) != "" {
				payload["run_id"] = strings.TrimSpace(runID)
			}
			return "learning.ingest", payload, nil
		},
	}

	learningUpdate := &commandDefinition{
		name: "update",
		help: "Update a Learning Radar topic's mastery status, notes, or linked Markdown note file",
		options: []optionDefinition{
			{name: "topic_id", flags: []string{"--topic-id"}, metavar: "TOPIC_ID", kind: kindString, required: true, help: "Learning topic ID"},
			{name: "status", flags: []string{"--status"}, metavar: "STATUS", kind: kindString, help: "New status: open, learning, review_due, mastered, snoozed, dismissed"},
			{name: "notes", flags: []string{"--notes"}, metavar: "NOTES", kind: kindString, help: "Concise personal study notes"},
			{name: "notes_file", flags: []string{"--notes-file"}, metavar: "PATH", kind: kindString, help: "Path to saved Markdown note file"},
			{name: "snooze_days", flags: []string{"--snooze-days"}, metavar: "DAYS", kind: kindInteger, help: "Snooze days when status=snoozed (default 14)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{
				"topic_id": strings.TrimSpace(values["topic_id"].(string)),
			}
			if s, ok := values["status"].(string); ok && strings.TrimSpace(s) != "" {
				payload["status"] = strings.TrimSpace(s)
			}
			if n, ok := values["notes"].(string); ok && strings.TrimSpace(n) != "" {
				payload["study_notes"] = strings.TrimSpace(n)
			}
			if p, ok := values["notes_file"].(string); ok && strings.TrimSpace(p) != "" {
				payload["notes_file_path"] = strings.TrimSpace(p)
			}
			if d, ok := values["snooze_days"].(int); ok && d > 0 {
				payload["snooze_days"] = d
			}
			return "learning.update", payload, nil
		},
	}

	learningScan := &commandDefinition{
		name: "scan",
		help: "Trigger a manual Learning Radar scan via the bound Mentor Bot",
		options: []optionDefinition{
			{name: "days", flags: []string{"--days"}, metavar: "DAYS", kind: kindInteger, help: "Lookback window in days (7, 14, or 30)"},
			{name: "bot", flags: []string{"--bot"}, metavar: "BOT", kind: kindString, help: "Optional Mentor Bot ID or slug override"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if d, ok := values["days"].(int); ok && d > 0 {
				payload["lookback_days"] = d
			}
			if b, ok := values["bot"].(string); ok && strings.TrimSpace(b) != "" {
				payload["bot_id"] = strings.TrimSpace(b)
			}
			return "learning.scan", payload, nil
		},
	}

	learningCmd := &commandDefinition{
		name: "learning",
		help: "Interact with Astrorder Learning Radar (status, ingest, update, scan)",
		children: []*commandDefinition{
			learningStatus,
			learningIngest,
			learningUpdate,
			learningScan,
		},
	}

	extList := simple("list", "List capabilities exposed by enabled extensions", "ext.list")
	extCall := &commandDefinition{
		name:              "call",
		help:              "Invoke an extension capability by plugin ID and capability ID",
		allowDynamicFlags: true,
		options: []optionDefinition{
			{name: "plugin_id", metavar: "plugin_id", kind: kindString, positional: true, required: true, help: "Extension/plugin ID"},
			{name: "capability_id", metavar: "capability_id", kind: kindString, positional: true, required: true, help: "Capability ID within the plugin"},
			{name: "json", flags: []string{"--json"}, metavar: "JSON", kind: kindJSON, help: "JSON object payload"},
			{name: "workspace", flags: []string{"--workspace"}, metavar: "WORKSPACE", kind: kindString, help: "Workspace directory override"},
			{name: "project", flags: []string{"--project"}, metavar: "PROJECT", kind: kindString, help: "Project identifier override"},
			{name: "output", flags: []string{"--output", "-o"}, metavar: "OUTPUT_FILE", kind: kindString, help: "Save returned image(s) to file path (auto-saved to temp dir when omitted)"},
			{name: "param", flags: []string{"-p", "--param"}, metavar: "KEY=VALUE", kind: kindString, repeatable: true, help: "Additional key=value parameter (repeatable)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			pluginID := strings.TrimSpace(values["plugin_id"].(string))
			capID := strings.TrimSpace(values["capability_id"].(string))
			if pluginID == "" || containsWhitespace(pluginID) {
				return "", nil, fmt.Errorf("invalid plugin_id: %q", pluginID)
			}
			if capID == "" || containsWhitespace(capID) {
				return "", nil, fmt.Errorf("invalid capability_id: %q", capID)
			}
			payload := map[string]any{}
			if rawJSON, ok := values["json"].(string); ok && rawJSON != "" {
				obj, err := decodeObject(rawJSON)
				if err != nil {
					if err.Error() == "--input must be a JSON object" {
						return "", nil, errors.New("--json must be a JSON object")
					}
					return "", nil, fmt.Errorf("invalid --json JSON: %w", err)
				}
				payload = obj
			}
			for _, key := range []string{"workspace", "project"} {
				if s, ok := values[key].(string); ok && strings.TrimSpace(s) != "" {
					payload[key] = strings.TrimSpace(s)
				}
			}
			if params, ok := values["param"].([]string); ok {
				for _, entry := range params {
					k, v, hasEq := strings.Cut(entry, "=")
					k = strings.TrimSpace(k)
					if !hasEq || k == "" {
						return "", nil, fmt.Errorf("invalid --param %q: expected key=value", entry)
					}
					payload[k] = v
				}
			}
			if extra, ok := values["__dynamic_flags__"].(map[string]string); ok {
				for k, v := range extra {
					payload[k] = v
				}
			}
			return "ext." + pluginID + "." + capID, payload, nil
		},
		handleResult: materializeExtensionImages,
	}
	extCmd := &commandDefinition{
		name: "ext",
		help: "List and invoke Astrorder extension/plugin capabilities",
		children: []*commandDefinition{
			extList,
			extCall,
		},
	}

	projectsList := &commandDefinition{
		name: "list",
		help: "List all projects on this Astrorder instance (with live session counts, last_active_at, and tag filtering)",
		options: []optionDefinition{
			{name: "tag", flags: []string{"--tag", "--tags"}, metavar: "TAG", kind: kindString, help: "Filter projects by tag(s), comma-separated (e.g. 办公)"},
			{name: "office_only", flags: []string{"--office-only"}, kind: kindBool, help: "List only office-tagged (办公) projects"},
			{name: "query", flags: []string{"--query", "-q"}, metavar: "QUERY", kind: kindString, help: "Substring filter across project name, workspace, and tags"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if t, ok := values["tag"].(string); ok && strings.TrimSpace(t) != "" {
				payload["tag"] = strings.TrimSpace(t)
			}
			if b, ok := values["office_only"].(bool); ok && b {
				payload["office_only"] = true
			}
			if q, ok := values["query"].(string); ok && strings.TrimSpace(q) != "" {
				payload["query"] = strings.TrimSpace(q)
			}
			return "projects.list", payload, nil
		},
	}
	projectsCreate := &commandDefinition{
		name: "create",
		help: "Register a project workspace on this Astrorder instance (idempotent; optional --mkdir for local paths and --tags)",
		options: []optionDefinition{
			{name: "workspace", flags: []string{"--workspace"}, metavar: "PATH", kind: kindString, required: true, help: "Absolute workspace directory path"},
			{name: "name", flags: []string{"--name"}, metavar: "NAME", kind: kindString, help: "Optional project display name (defaults to folder name)"},
			{name: "agent_id", flags: []string{"--agent-id"}, metavar: "AGENT_ID", kind: kindString, help: "Optional default agent id (defaults to caller agent)"},
			{name: "connection_id", flags: []string{"--connection-id"}, metavar: "CONNECTION_ID", kind: kindString, help: "Optional machine/SSH connection id (defaults to caller connection or local)"},
			{name: "create_dir", flags: []string{"--mkdir", "--create-dir"}, kind: kindBool, help: "Create the directory on disk if missing (local machine only)"},
			{name: "tags", flags: []string{"--tags", "--tag"}, metavar: "TAGS", kind: kindString, help: "Optional comma-separated tags (e.g. 公司 or 办公,公司)"},
			{name: "office_mode", flags: []string{"--office"}, kind: kindBool, help: "Enable UI office workbench mode (办公)"},
			{name: "sensitivity", flags: []string{"--sensitivity"}, metavar: "LEVEL", kind: kindString, help: "Optional project sensitivity level: normal | high"},
			{name: "shared_profile", flags: []string{"--shared-profile", "--shared-profile-paths"}, metavar: "PATH", kind: kindString, repeatable: true, help: "Optional shared work preference Markdown file path(s)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			workspace := strings.TrimSpace(values["workspace"].(string))
			if workspace == "" {
				return "", nil, errors.New("--workspace must not be empty")
			}
			payload := map[string]any{"workspace": workspace}
			for _, key := range []string{"name", "agent_id", "connection_id"} {
				if s, ok := values[key].(string); ok && strings.TrimSpace(s) != "" {
					payload[key] = strings.TrimSpace(s)
				}
			}
			if b, ok := values["create_dir"].(bool); ok && b {
				payload["create_dir"] = true
			}
			if tags, ok := values["tags"].(string); ok && strings.TrimSpace(tags) != "" {
				payload["tags"] = strings.TrimSpace(tags)
			}
			if b, ok := values["office_mode"].(bool); ok && b {
				payload["office_mode"] = true
			}
			if sens, ok := values["sensitivity"].(string); ok && strings.TrimSpace(sens) != "" {
				payload["sensitivity"] = strings.TrimSpace(sens)
			}
			if profs, ok := values["shared_profile"].([]string); ok && len(profs) > 0 {
				var flat []string
				for _, item := range profs {
					for _, p := range strings.Split(item, ",") {
						if clean := strings.TrimSpace(p); clean != "" {
							flat = append(flat, clean)
						}
					}
				}
				if len(flat) > 0 {
					payload["shared_profile_paths"] = flat
				}
			}
			return "projects.create", payload, nil
		},
	}
	projectsRename := &commandDefinition{
		name: "rename",
		help: "Rename a project's display name in Astrorder without changing its filesystem workspace path",
		options: []optionDefinition{
			{name: "name", flags: []string{"--name"}, metavar: "NAME", kind: kindString, required: true, help: "New display name in Astrorder"},
			{name: "workspace", flags: []string{"--workspace"}, metavar: "PATH", kind: kindString, help: "Workspace path of the project to rename"},
			{name: "project_key", flags: []string{"--project-key"}, metavar: "KEY", kind: kindString, help: "Exact project id from `aoa projects`"},
			{name: "project_id", flags: []string{"--project-id"}, metavar: "PROJECT_ID", kind: kindString, help: "Short project_id"},
			{name: "connection_id", flags: []string{"--connection-id"}, metavar: "CONNECTION_ID", kind: kindString, help: "Optional machine/SSH connection id"},
			{name: "agent_id", flags: []string{"--agent-id"}, metavar: "AGENT_ID", kind: kindString, help: "Optional agent id when promoting an implicit workspace"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			name := strings.TrimSpace(values["name"].(string))
			if name == "" {
				return "", nil, errors.New("--name must not be empty")
			}
			payload := map[string]any{"name": name}
			hasTarget := false
			for _, key := range []string{"workspace", "project_key", "project_id"} {
				if s, ok := values[key].(string); ok && strings.TrimSpace(s) != "" {
					payload[key] = strings.TrimSpace(s)
					hasTarget = true
				}
			}
			if !hasTarget {
				return "", nil, errors.New("at least one of --workspace, --project-key, or --project-id is required")
			}
			for _, key := range []string{"connection_id", "agent_id"} {
				if s, ok := values[key].(string); ok && strings.TrimSpace(s) != "" {
					payload[key] = strings.TrimSpace(s)
				}
			}
			return "projects.rename", payload, nil
		},
	}
	projectsUpdate := &commandDefinition{
		name: "update",
		help: "Update a project's display name, tags (e.g. 办公), or UI office mode",
		options: []optionDefinition{
			{name: "project", flags: []string{"--project"}, metavar: "PROJECT", kind: kindString, help: "Target project name, key, or workspace"},
			{name: "workspace", flags: []string{"--workspace"}, metavar: "PATH", kind: kindString, help: "Workspace path of the target project"},
			{name: "project_key", flags: []string{"--project-key"}, metavar: "KEY", kind: kindString, help: "Exact project id from `aoa projects`"},
			{name: "project_id", flags: []string{"--project-id"}, metavar: "PROJECT_ID", kind: kindString, help: "Short project_id"},
			{name: "connection_id", flags: []string{"--connection-id"}, metavar: "CONNECTION_ID", kind: kindString, help: "Optional machine/SSH connection id"},
			{name: "name", flags: []string{"--name"}, metavar: "NAME", kind: kindString, help: "Optional updated display name"},
			{name: "tags", flags: []string{"--tags", "--tag"}, metavar: "TAGS", kind: kindString, help: "Replace project tags (comma-separated; empty string clears)"},
			{name: "add_tags", flags: []string{"--add-tags"}, metavar: "TAGS", kind: kindString, help: "Comma-separated tags to add"},
			{name: "remove_tags", flags: []string{"--remove-tags"}, metavar: "TAGS", kind: kindString, help: "Comma-separated tags to remove"},
			{name: "office_mode", flags: []string{"--office"}, metavar: "BOOL", kind: kindString, help: "Set UI office workbench mode (true or false)"},
			{name: "sensitivity", flags: []string{"--sensitivity"}, metavar: "LEVEL", kind: kindString, help: "Set project sensitivity level (normal or high)"},
			{name: "shared_profile", flags: []string{"--shared-profile", "--shared-profile-paths"}, metavar: "PATH", kind: kindString, repeatable: true, help: "Set project shared work preference Markdown file path(s) (pass empty string to clear)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			hasTarget := false
			for _, key := range []string{"project", "workspace", "project_key", "project_id"} {
				if s, ok := values[key].(string); ok && strings.TrimSpace(s) != "" {
					payload[key] = strings.TrimSpace(s)
					hasTarget = true
				}
			}
			if !hasTarget {
				return "", nil, errors.New("at least one of --project, --workspace, --project-key, or --project-id is required")
			}
			if c, ok := values["connection_id"].(string); ok && strings.TrimSpace(c) != "" {
				payload["connection_id"] = strings.TrimSpace(c)
			}
			hasUpdate := false
			if n, ok := values["name"].(string); ok && strings.TrimSpace(n) != "" {
				payload["name"] = strings.TrimSpace(n)
				hasUpdate = true
			}
			if raw, present := values["tags"]; present {
				payload["tags"] = strings.TrimSpace(raw.(string))
				hasUpdate = true
			}
			if raw, ok := values["add_tags"].(string); ok && strings.TrimSpace(raw) != "" {
				payload["add_tags"] = strings.TrimSpace(raw)
				hasUpdate = true
			}
			if raw, ok := values["remove_tags"].(string); ok && strings.TrimSpace(raw) != "" {
				payload["remove_tags"] = strings.TrimSpace(raw)
				hasUpdate = true
			}
			if raw, ok := values["office_mode"].(string); ok && strings.TrimSpace(raw) != "" {
				b, err := strconv.ParseBool(strings.TrimSpace(raw))
				if err != nil {
					return "", nil, fmt.Errorf("invalid --office value %q (must be true or false)", raw)
				}
				payload["office_mode"] = b
				hasUpdate = true
			}
			if raw, ok := values["sensitivity"].(string); ok && strings.TrimSpace(raw) != "" {
				payload["sensitivity"] = strings.TrimSpace(raw)
				hasUpdate = true
			}
			if rawProfs, present := values["shared_profile"]; present {
				profs, _ := rawProfs.([]string)
				var flat []string
				for _, item := range profs {
					for _, p := range strings.Split(item, ",") {
						if clean := strings.TrimSpace(p); clean != "" {
							flat = append(flat, clean)
						}
					}
				}
				payload["shared_profile_paths"] = flat
				hasUpdate = true
			}
			if !hasUpdate {
				return "", nil, errors.New("at least one of --name, --tags, --add-tags, --remove-tags, --office, --sensitivity, or --shared-profile is required")
			}
			return "projects.update", payload, nil
		},
	}
	projectsCmd := &commandDefinition{
		name: "projects",
		help: "List, create, rename, or update Astrorder projects",
		children: []*commandDefinition{
			projectsList,
			projectsCreate,
			projectsRename,
			projectsUpdate,
		},
		capability: func(map[string]any, Config) (string, map[string]any, error) {
			return "projects.list", map[string]any{}, nil
		},
	}

	watchList := simple("list", "List configured directory file sentinel watch rules", "workspace.watch.list")
	watchAdd := &commandDefinition{
		name: "add",
		help: "Register a directory file sentinel watch (Windows local or WSL/SSH path)",
		options: []optionDefinition{
			{name: "path", flags: []string{"--path"}, metavar: "PATH", kind: kindString, required: true, help: "Absolute directory path to watch (Windows or POSIX/WSL)"},
			{name: "name", flags: []string{"--name"}, metavar: "NAME", kind: kindString, help: "Optional display name for this watch rule"},
			{name: "project", flags: []string{"--project", "--project-name"}, metavar: "PROJECT", kind: kindString, help: "Optional project name label attached to pushed events"},
			{name: "connection_id", flags: []string{"--connection-id"}, metavar: "CONNECTION_ID", kind: kindString, help: "Optional SSH/WSL connection ID (omit for local host or auto-detected WSL)"},
			{name: "target_session", flags: []string{"--target-session-key"}, metavar: "SESSION_KEY", kind: kindString, help: "Optional override session key (defaults to office:command_center)"},
			{name: "debounce", flags: []string{"--debounce", "--debounce-seconds"}, metavar: "SECONDS", kind: kindInteger, help: "Debounce coalescing window in seconds (default 4)"},
			{name: "no_recursive", flags: []string{"--no-recursive"}, kind: kindBool, help: "Watch only the top-level directory without recursing"},
			{name: "ignore", flags: []string{"--ignore"}, metavar: "PATTERN", kind: kindString, repeatable: true, help: "Additional ignore glob/substring pattern (repeatable or comma-separated)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			p := strings.TrimSpace(values["path"].(string))
			if p == "" {
				return "", nil, errors.New("--path must not be empty")
			}
			payload := map[string]any{"path": p}
			if s, ok := values["name"].(string); ok && strings.TrimSpace(s) != "" {
				payload["name"] = strings.TrimSpace(s)
			}
			if s, ok := values["project"].(string); ok && strings.TrimSpace(s) != "" {
				payload["project_name"] = strings.TrimSpace(s)
			}
			if s, ok := values["connection_id"].(string); ok && strings.TrimSpace(s) != "" {
				payload["connection_id"] = strings.TrimSpace(s)
			}
			if s, ok := values["target_session"].(string); ok && strings.TrimSpace(s) != "" {
				payload["target_session_key"] = strings.TrimSpace(s)
			}
			if n, ok := values["debounce"].(int); ok && n > 0 {
				payload["debounce_seconds"] = n
			}
			if b, ok := values["no_recursive"].(bool); ok && b {
				payload["recursive"] = false
			}
			if igs, ok := values["ignore"].([]string); ok && len(igs) > 0 {
				var flat []string
				for _, item := range igs {
					for _, part := range strings.Split(item, ",") {
						if clean := strings.TrimSpace(part); clean != "" {
							flat = append(flat, clean)
						}
					}
				}
				if len(flat) > 0 {
					payload["ignore_patterns"] = flat
				}
			}
			return "workspace.watch.add", payload, nil
		},
	}
	watchRemove := &commandDefinition{
		name: "remove",
		help: "Remove a configured directory file sentinel watch rule by --id or --path",
		options: []optionDefinition{
			{name: "id", flags: []string{"--id"}, metavar: "WATCH_ID", kind: kindString, help: "Watch rule ID from `aoa watch list`"},
			{name: "path", flags: []string{"--path"}, metavar: "PATH", kind: kindString, help: "Watched directory path if --id is omitted"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if id, ok := values["id"].(string); ok && strings.TrimSpace(id) != "" {
				payload["id"] = strings.TrimSpace(id)
			}
			if p, ok := values["path"].(string); ok && strings.TrimSpace(p) != "" {
				payload["path"] = strings.TrimSpace(p)
			}
			if len(payload) == 0 {
				return "", nil, errors.New("--id or --path is required")
			}
			return "workspace.watch.remove", payload, nil
		},
	}
	watchCmd := &commandDefinition{
		name: "watch",
		help: "Manage persistent directory file sentinel watches (list, add, remove)",
		children: []*commandDefinition{
			watchList,
			watchAdd,
			watchRemove,
		},
		capability: func(map[string]any, Config) (string, map[string]any, error) {
			return "workspace.watch.list", map[string]any{}, nil
		},
	}

	governanceGet := simple("get", "Inspect shared work preference pack bindings and high-sensitivity guardrail rules", "governance.get")
	governanceSet := &commandDefinition{
		name: "set",
		help: "Configure tag shared work preference packs and high-sensitivity masking-gateway rules",
		options: []optionDefinition{
			{name: "tag", flags: []string{"--tag"}, metavar: "TAG", kind: kindString, help: "Business tag to bind shared preference paths (e.g. 公司)"},
			{name: "shared_profile", flags: []string{"--shared-profile", "--shared-profile-paths"}, metavar: "PATH", kind: kindString, repeatable: true, help: "Markdown preference file path(s) to bind to --tag (pass empty string to clear)"},
			{name: "sensitivity_rules", flags: []string{"--sensitivity-rules"}, metavar: "RULES", kind: kindString, help: "Replace global sensitivity wildcard rules (comma-separated)"},
			{name: "add_sensitivity_rule", flags: []string{"--add-sensitivity-rule"}, metavar: "RULE", kind: kindString, repeatable: true, help: "Add a global sensitivity wildcard rule (repeatable)"},
			{name: "remove_sensitivity_rule", flags: []string{"--remove-sensitivity-rule"}, metavar: "RULE", kind: kindString, repeatable: true, help: "Remove a global sensitivity wildcard rule (repeatable)"},
			{name: "max_chars", flags: []string{"--max-chars"}, metavar: "N", kind: kindInteger, help: "Max total characters injected from shared profile packs (500..24000)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{}
			if t, ok := values["tag"].(string); ok && strings.TrimSpace(t) != "" {
				payload["tag"] = strings.TrimSpace(t)
				var flat []string
				if rawProfs, present := values["shared_profile"]; present {
					profs, _ := rawProfs.([]string)
					for _, item := range profs {
						for _, p := range strings.Split(item, ",") {
							if clean := strings.TrimSpace(p); clean != "" {
								flat = append(flat, clean)
							}
						}
					}
					payload["shared_profile_paths"] = flat
				} else {
					return "", nil, errors.New("--shared-profile is required when --tag is specified")
				}
			}
			if raw, present := values["sensitivity_rules"]; present {
				payload["sensitivity_rules"] = strings.TrimSpace(raw.(string))
			}
			if addRules, ok := values["add_sensitivity_rule"].([]string); ok && len(addRules) > 0 {
				payload["add_sensitivity_rules"] = addRules
			}
			if remRules, ok := values["remove_sensitivity_rule"].([]string); ok && len(remRules) > 0 {
				payload["remove_sensitivity_rules"] = remRules
			}
			if n, ok := values["max_chars"].(int); ok && n > 0 {
				payload["shared_profile_max_chars"] = n
			}
			if len(payload) == 0 {
				return "", nil, errors.New("at least one governance setting flag is required")
			}
			return "governance.update", payload, nil
		},
	}
	governanceCmd := &commandDefinition{
		name: "governance",
		help: "Manage cross-agent shared work preference packs and high-sensitivity guardrails (get, set)",
		children: []*commandDefinition{
			governanceGet,
			governanceSet,
		},
		capability: func(map[string]any, Config) (string, map[string]any, error) {
			return "governance.get", map[string]any{}, nil
		},
	}

	return &commandDefinition{
		children: []*commandDefinition{
			catalog,
			invoke,
			sessions,
			schedulesCmd,
			todosCmd,
			meetingsCmd,
			buildMindCommand(),
			watchCmd,
			governanceCmd,
			botsCmd,
			buildSecretsCommand(),
			gitlabCmd,
			learningCmd,
			extCmd,
			browser,
			buildDesktopCommand(),
			simple("agents", "", "agents.list"),
			simple("machines", "", "machines.list"),
			projectsCmd,
			bind,
		},
	}
}

// Registrations returns a fresh command catalog derived from the same command
// definitions used by Run. It intentionally contains no environment values.
func Registrations() []Registration {
	var result []Registration
	var walk func(*commandDefinition, []string)
	walk = func(command *commandDefinition, parents []string) {
		for _, child := range command.children {
			path := append(append([]string(nil), parents...), child.name)
			options := effectiveOptions(child)
			registered := make([]OptionRegistration, 0, len(options))
			for _, option := range options {
				flags := append([]string(nil), option.flags...)
				registered = append(registered, OptionRegistration{
					Name: option.name, Flags: flags, Metavar: option.metavar, Type: string(option.kind),
					Positional: option.positional, Required: option.required,
					HasDefault: option.hasDefault, Default: option.defaultValue, Help: option.help,
				})
			}
			result = append(result, Registration{
				Program: programName, Command: strings.Join(path, " "),
				Summary: child.help, Options: registered,
			})
			walk(child, path)
		}
	}
	walk(commandRoot, nil)
	return result
}

func effectiveOptions(command *commandDefinition) []optionDefinition {
	result := make([]optionDefinition, 0, len(command.options)+1)
	result = append(result, helpOption)
	result = append(result, command.options...)
	return result
}

type parseResult struct {
	command *commandDefinition
	path    []string
	values  map[string]any
	help    bool
}

type parseFailure struct {
	command *commandDefinition
	path    []string
	message string
}

func (failure *parseFailure) Error() string { return failure.message }

// Run executes the CLI with injected streams and environment lookup. It
// returns a process-style exit code and never closes the supplied streams.
func Run(ctx context.Context, args []string, in io.Reader, out, errWriter io.Writer, envLookup EnvLookup) int {
	if envLookup == nil {
		envLookup = os.LookupEnv
	}
	if executable, err := os.Executable(); err == nil {
		resolved, err := installationEnvironment(envLookup, executable, os.ReadFile)
		if err != nil {
			fmt.Fprintln(errWriter, err)
			return 1
		}
		envLookup = resolved
	}
	return RunWithConfig(ctx, args, in, out, errWriter, envLookup, Config{})
}

// RunWithConfig is Run with injectable bounded transport dependencies.
func RunWithConfig(ctx context.Context, args []string, in io.Reader, out, errWriter io.Writer, envLookup EnvLookup, config Config) int {
	if ctx == nil {
		ctx = context.Background()
	}
	if envLookup == nil {
		envLookup = os.LookupEnv
	}
	if handled, code := tryRunSecretsExec(ctx, args, in, out, errWriter, envLookup, config); handled {
		return code
	}
	_ = in
	parsed, err := parse(args)
	if err != nil {
		failure := err.(*parseFailure)
		writeUsage(errWriter, failure.command, failure.path)
		program := programName
		if len(failure.path) > 0 {
			program += " " + strings.Join(failure.path, " ")
		}
		_, _ = fmt.Fprintf(errWriter, "%s: error: %s\n", program, failure.message)
		return 2
	}
	if parsed.help {
		writeHelp(out, parsed.command, parsed.path)
		return 0
	}
	capability, payload, err := parsed.command.capability(parsed.values, config)
	if err != nil {
		_, _ = fmt.Fprintln(errWriter, err)
		return 1
	}
	if capability == "" {
		encoder := json.NewEncoder(out)
		encoder.SetEscapeHTML(false)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(payload); err != nil {
			_, _ = fmt.Fprintf(errWriter, "write output: %v\n", err)
			return 1
		}
		return 0
	}
	result, err := invoke(ctx, capability, payload, envLookup, config)
	if err != nil {
		_, _ = fmt.Fprintln(errWriter, err)
		return 1
	}
	var outputData any = result
	if parsed.command.handleResult != nil {
		outputData, err = parsed.command.handleResult(result, parsed.values, config)
		if err != nil {
			_, _ = fmt.Fprintln(errWriter, err)
			return 1
		}
	}
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(outputData); err != nil {
		_, _ = fmt.Fprintf(errWriter, "write output: %v\n", err)
		return 1
	}
	return 0
}

func parse(args []string) (*parseResult, error) {
	command := commandRoot
	path := []string{}
	remaining := args
	for len(command.children) > 0 {
		if len(remaining) > 0 && (remaining[0] == "-h" || remaining[0] == "--help") {
			return &parseResult{command: command, path: path, help: true}, nil
		}
		if len(remaining) == 0 {
			if command.capability != nil {
				break
			}
			name := "cmd"
			if len(path) > 0 {
				name = path[len(path)-1] + "_cmd"
			}
			return nil, &parseFailure{command: command, path: path, message: "the following arguments are required: " + name}
		}
		name := remaining[0]
		var next *commandDefinition
		for _, child := range command.children {
			if child.name == name {
				next = child
				break
			}
		}
		if next == nil {
			choices := childNames(command)
			destination := "cmd"
			if len(path) > 0 {
				destination = path[len(path)-1] + "_cmd"
			}
			message := fmt.Sprintf("argument %s: invalid choice: %s (choose from %s)", destination, argumentRepr(name), strings.Join(choices, ", "))
			return nil, &parseFailure{command: command, path: path, message: message}
		}
		command = next
		path = append(path, name)
		remaining = remaining[1:]
	}
	if containsHelp(remaining) {
		return &parseResult{command: command, path: path, help: true}, nil
	}
	values, err := parseLeaf(command, remaining)
	if err != nil {
		return nil, &parseFailure{command: command, path: path, message: err.Error()}
	}
	return &parseResult{command: command, path: path, values: values}, nil
}

func containsHelp(args []string) bool {
	for _, argument := range args {
		if argument == "-h" || argument == "--help" {
			return true
		}
	}
	return false
}

func parseLeaf(command *commandDefinition, args []string) (map[string]any, error) {
	values := make(map[string]any)
	for _, option := range command.options {
		if option.hasDefault {
			values[option.name] = option.defaultValue
		}
	}
	var positionals []string
	endOptions := false
	for index := 0; index < len(args); index++ {
		argument := args[index]
		if argument == "--" && !endOptions {
			endOptions = true
			continue
		}
		if !endOptions && strings.HasPrefix(argument, "-") {
			flagName := argument
			inlineValue := ""
			hasInlineValue := false
			if split := strings.IndexByte(argument, '='); split >= 0 {
				flagName = argument[:split]
				inlineValue = argument[split+1:]
				hasInlineValue = true
			}
			option := findFlag(command, flagName)
			if option == nil {
				if command.allowDynamicFlags && strings.HasPrefix(flagName, "--") && len(flagName) > 2 {
					var raw string
					if hasInlineValue {
						raw = inlineValue
					} else {
						index++
						if index >= len(args) {
							return nil, fmt.Errorf("argument %s: expected one argument", flagName)
						}
						raw = args[index]
					}
					dynKey := strings.ReplaceAll(strings.TrimPrefix(flagName, "--"), "-", "_")
					if dynKey == "" {
						return nil, fmt.Errorf("unrecognized arguments: %s", argument)
					}
					extra, _ := values["__dynamic_flags__"].(map[string]string)
					if extra == nil {
						extra = map[string]string{}
						values["__dynamic_flags__"] = extra
					}
					extra[dynKey] = raw
					continue
				}
				return nil, fmt.Errorf("unrecognized arguments: %s", argument)
			}
			if option.kind == kindBool {
				if hasInlineValue {
					value, err := parseValue(*option, inlineValue)
					if err != nil {
						return nil, err
					}
					values[option.name] = value
				} else {
					values[option.name] = true
				}
				continue
			}
			var raw string
			if hasInlineValue {
				raw = inlineValue
			} else {
				index++
				if index >= len(args) {
					return nil, fmt.Errorf("argument %s: expected one argument", flagName)
				}
				raw = args[index]
			}
			value, err := parseValue(*option, raw)
			if err != nil {
				return nil, err
			}
			if option.repeatable {
				existing, _ := values[option.name].([]string)
				if s, ok := value.(string); ok {
					values[option.name] = append(existing, s)
				}
			} else {
				values[option.name] = value
			}
			continue
		}
		positionals = append(positionals, argument)
	}
	positionalDefinitions := make([]optionDefinition, 0)
	for _, option := range command.options {
		if option.positional {
			positionalDefinitions = append(positionalDefinitions, option)
		}
	}
	if len(positionals) > len(positionalDefinitions) {
		return nil, fmt.Errorf("unrecognized arguments: %s", strings.Join(positionals[len(positionalDefinitions):], " "))
	}
	for index, option := range positionalDefinitions {
		if index >= len(positionals) {
			if option.required {
				return nil, fmt.Errorf("the following arguments are required: %s", option.name)
			}
			continue
		}
		value, err := parseValue(option, positionals[index])
		if err != nil {
			return nil, err
		}
		values[option.name] = value
	}
	for _, option := range command.options {
		if !option.positional && option.required {
			if _, ok := values[option.name]; !ok {
				flagName := option.name
				if len(option.flags) > 0 {
					flagName = option.flags[0]
				}
				return nil, fmt.Errorf("the following arguments are required: %s", flagName)
			}
		}
	}
	return values, nil
}

func findFlag(command *commandDefinition, name string) *optionDefinition {
	for index := range command.options {
		for _, flagName := range command.options[index].flags {
			if flagName == name {
				return &command.options[index]
			}
		}
	}
	return nil
}

func parseValue(option optionDefinition, raw string) (any, error) {
	switch option.kind {
	case kindString:
		return raw, nil
	case kindInteger:
		value, err := strconv.Atoi(raw)
		if err != nil {
			return nil, fmt.Errorf("argument %s: invalid int value: %s", option.flags[0], argumentRepr(raw))
		}
		return value, nil
	case kindBool:
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "true", "1", "yes":
			return true, nil
		case "false", "0", "no":
			return false, nil
		default:
			return nil, fmt.Errorf("argument %s: invalid bool value: %s", option.flags[0], argumentRepr(raw))
		}
	case kindJSON:
		return raw, nil
	default:
		return nil, fmt.Errorf("unsupported option type %q", option.kind)
	}
}

func decodeObject(raw string) (map[string]any, error) {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	if err := requireEOF(decoder); err != nil {
		return nil, err
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, errors.New("--input must be a JSON object")
	}
	return object, nil
}

func readInputFile(filePath string, config Config) (map[string]any, error) {
	readFile := config.ReadFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	data, err := readFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("read --input-file %s: %w", filePath, err)
	}
	limit := config.MaxBodyBytes
	if limit <= 0 {
		limit = defaultMaxBodyBytes
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("--input-file %s exceeds maximum size of %d bytes", filePath, limit)
	}
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("--input-file %s contains invalid UTF-8", filePath)
	}
	// Windows PowerShell 5.1 commonly writes UTF-8 with a BOM. Strip it after
	// validation so the JSON decoder sees a plain object.
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, fmt.Errorf("invalid --input-file JSON: %w", err)
	}
	if err := requireEOF(decoder); err != nil {
		return nil, fmt.Errorf("invalid --input-file JSON: %w", err)
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, errors.New("--input-file must contain a JSON object")
	}
	return object, nil
}

func requireEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("unexpected data after JSON value")
		}
		return err
	}
	return nil
}

func invoke(ctx context.Context, capability string, payload map[string]any, envLookup EnvLookup, config Config) (json.RawMessage, error) {
	if requiresCaller(capability) {
		caller, err := resolveCaller(envLookup, config)
		if err != nil {
			return nil, fmt.Errorf("caller resolution failed: %w", err)
		}
		if payload == nil {
			payload = make(map[string]any)
		}
		if err := injectCaller(payload, caller); err != nil {
			return nil, fmt.Errorf("caller injection failed: %w", err)
		}
		if strings.HasPrefix(capability, "browser.") {
			if sKey, ok := payload["session_key"].(string); !ok || strings.TrimSpace(sKey) == "" {
				payload["session_key"] = caller.AgentID + "::" + caller.SessionID
			}
		}
		if err := applyCallerScope(capability, payload, caller); err != nil {
			return nil, fmt.Errorf("caller scope failed: %w", err)
		}
	}
	baseURL := defaultBaseURL
	if value, ok := envLookup("ASTRORDER_AGENT_URL"); ok && value != "" {
		baseURL = value
	}
	token, err := resolveToken(envLookup, config, baseURL)
	if err != nil {
		return nil, err
	}
	body, err := marshalRequest(map[string]any{"capability": capability, "input": payload})
	if err != nil {
		return nil, fmt.Errorf("encode request: %w", err)
	}
	timeout := resolveRequestTimeout(capability, payload, config.RequestTimeout)
	requestContext, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestContext, http.MethodPost, strings.TrimRight(baseURL, "/")+invokePath, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("Astrorder agent API request failed: %s", safeTransportError(err))
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	client := clientFor(config.HTTPClient)
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("Astrorder agent API request failed: %s", safeTransportError(err))
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		limit := config.MaxErrorBodyBytes
		if limit <= 0 {
			limit = defaultMaxErrorBytes
		}
		detail, truncated, readErr := readBounded(response.Body, limit)
		if readErr != nil {
			return nil, fmt.Errorf("Astrorder agent API %d: read response body: %v", response.StatusCode, readErr)
		}
		text := strings.ToValidUTF8(string(detail), "\uFFFD")
		if truncated {
			text += "... (truncated)"
		}
		return nil, fmt.Errorf("Astrorder agent API %d: %s", response.StatusCode, text)
	}
	limit := config.MaxBodyBytes
	if limit <= 0 {
		limit = defaultMaxBodyBytes
	}
	raw, truncated, err := readBounded(response.Body, limit)
	if err != nil {
		return nil, fmt.Errorf("Astrorder agent API response: %v", err)
	}
	if truncated {
		return nil, fmt.Errorf("Astrorder agent API response exceeds %d bytes", limit)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var validated any
	if err := decoder.Decode(&validated); err != nil {
		return nil, fmt.Errorf("Astrorder agent API returned invalid JSON: %v", err)
	}
	if err := requireEOF(decoder); err != nil {
		return nil, fmt.Errorf("Astrorder agent API returned invalid JSON: %v", err)
	}
	return json.RawMessage(raw), nil
}

func parsePayloadTimeoutSec(payload map[string]any) int {
	if len(payload) == 0 {
		return 0
	}
	for _, key := range []string{"timeout_sec", "timeout_seconds"} {
		raw, ok := payload[key]
		if !ok || raw == nil {
			continue
		}
		switch v := raw.(type) {
		case float64:
			if v > 0 {
				return int(v)
			}
		case int:
			if v > 0 {
				return v
			}
		case int64:
			if v > 0 {
				return int(v)
			}
		case string:
			if parsed, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && parsed > 0 {
				return parsed
			}
		}
	}
	return 0
}

func resolveRequestTimeout(capability string, payload map[string]any, configured time.Duration) time.Duration {
	if configured > 0 {
		return configured
	}
	timeout := defaultRequestTimeout
	switch {
	case capability == "browser.run":
		timeout = browserRequestTimeout
	case capability == "sessions.handoff":
		timeout = 11 * time.Minute
	case capability == "ext.web-sentinel.remote_scrape":
		timeout = webSentinelScrapeTimeout
	case strings.HasPrefix(capability, "ext.web-sentinel."):
		timeout = 2 * time.Minute
	case strings.HasPrefix(capability, "ext.desktop-control."):
		timeout = 120 * time.Second
	case strings.HasPrefix(capability, "ext.colab-compute."):
		timeout = colabRequestTimeout
	case strings.HasPrefix(capability, "ext.im-bridge."):
		timeout = 3 * time.Minute
	}
	if sec := parsePayloadTimeoutSec(payload); sec > 0 {
		// Keep a 30s cushion above the backend action timeout so structured backend
		// errors return cleanly instead of being aborted early by the CLI HTTP client.
		desired := time.Duration(sec)*time.Second + 30*time.Second
		if desired > maxPayloadRequestTimeout {
			desired = maxPayloadRequestTimeout
		}
		if desired > timeout {
			timeout = desired
		}
	}
	return timeout
}

func clientFor(source *http.Client) *http.Client {
	if source == nil {
		return &http.Client{CheckRedirect: rejectRedirect}
	}
	copy := *source
	copy.CheckRedirect = rejectRedirect
	return &copy
}

func rejectRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func isAllowedLocalOrigin(rawURL string, hasCustomOpenEnv bool) bool {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	if strings.ToLower(parsed.Scheme) != "http" {
		return false
	}
	if parsed.User != nil {
		return false
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return false
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	hostname := strings.ToLower(parsed.Hostname())
	isLoopback := hostname == "127.0.0.1" || hostname == "localhost" || hostname == "::1" || hostname == "[::1]"
	if !isLoopback {
		return false
	}
	port := parsed.Port()
	if port == "" {
		return false
	}
	if hasCustomOpenEnv {
		return true
	}
	return port == "30001"
}

func resolveToken(envLookup EnvLookup, config Config, targetURL string) (string, error) {
	for _, key := range []string{"ASTRORDER_AGENT_TOKEN", "ASTRORDER_BROWSER_SECRET", "ASTRORDER_CONNECTOR_SECRET"} {
		if value, ok := envLookup(key); ok && value != "" {
			return value, nil
		}
	}
	path := ".token"
	if value, ok := envLookup("ASTRORDER_TOKEN_FILE"); ok && value != "" {
		path = value
	}
	readFile := config.ReadFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	if raw, err := readFile(path); err == nil {
		return strings.TrimSpace(string(raw)), nil
	}
	// When running the installed binary from another cwd without ASTRORDER_TOKEN_FILE,
	// also check sibling .token next to the executable (real OS runtime only).
	if config.ReadFile == nil {
		if _, explicitFile := envLookup("ASTRORDER_TOKEN_FILE"); !explicitFile {
			if exe, err := os.Executable(); err == nil && strings.TrimSpace(exe) != "" {
				exeDir := filepath.Dir(exe)
				for _, cand := range []string{
					filepath.Join(exeDir, ".token"),
					filepath.Join(filepath.Dir(exeDir), ".token"),
				} {
					if raw, rErr := os.ReadFile(cand); rErr == nil && strings.TrimSpace(string(raw)) != "" {
						return strings.TrimSpace(string(raw)), nil
					}
				}
			}
		}
	}

	// DPAPI fallback ONLY for local loopback origin:
	if isAllowedLocalOrigin(targetURL, config.OpenEnvironment != nil) {
		stateDir, _ := envLookup("ASTRORDER_STATE_DIR")
		if stateDir == "" {
			if localAppData, ok := envLookup("LOCALAPPDATA"); ok && localAppData != "" {
				stateDir = filepath.Join(localAppData, "Astrorder")
			} else if runtime.GOOS == "darwin" {
				if cfgDir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
					stateDir = filepath.Join(cfgDir, "Astrorder")
				}
			}
		}
		if stateDir != "" && filepath.IsAbs(stateDir) {
			openEnv := config.OpenEnvironment
			if openEnv == nil {
				openEnv = envstore.OpenEnvironment
			}
			if envMap, err := openEnv(stateDir); err == nil && envMap != nil {
				for _, key := range []string{"ASTRORDER_AGENT_TOKEN", "ASTRORDER_BROWSER_SECRET", "ASTRORDER_CONNECTOR_SECRET"} {
					if val, ok := envMap[key]; ok && val != "" {
						return val, nil
					}
				}
			}
		}
	}

	return "", errors.New("Missing Astrorder agent token (ASTRORDER_AGENT_TOKEN or .token)")
}

func marshalRequest(value any) ([]byte, error) {
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(body.Bytes(), []byte("\n")), nil
}

func readBounded(reader io.Reader, limit int64) ([]byte, bool, error) {
	limited := io.LimitReader(reader, limit+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return nil, false, err
	}
	if int64(len(body)) > limit {
		return body[:limit], true, nil
	}
	return body, false, nil
}

func safeTransportError(err error) string {
	var urlError *url.Error
	if errors.As(err, &urlError) && urlError.Err != nil {
		return urlError.Err.Error()
	}
	return err.Error()
}

func childNames(command *commandDefinition) []string {
	names := make([]string, 0, len(command.children))
	for _, child := range command.children {
		names = append(names, child.name)
	}
	return names
}

func argumentRepr(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "\\'") + "'"
}

func writeUsage(writer io.Writer, command *commandDefinition, path []string) {
	commandName := programName
	if len(path) > 0 {
		commandName += " " + strings.Join(path, " ")
	}
	var terms []string
	terms = append(terms, "[-h]")
	if len(command.children) > 0 {
		terms = append(terms, "{"+strings.Join(childNames(command), ",")+"} ...")
	} else {
		for _, positional := range []bool{false, true} {
			for _, option := range command.options {
				if option.positional != positional {
					continue
				}
				label := option.metavar
				if option.positional {
					terms = append(terms, label)
					continue
				}
				term := option.flags[0]
				if label != "" {
					term += " " + label
				}
				if !option.required {
					term = "[" + term + "]"
				}
				terms = append(terms, term)
			}
		}
	}
	prefix := "usage: " + commandName
	line := prefix
	continuation := strings.Repeat(" ", len(prefix)+1)
	for _, term := range terms {
		if len(line)+1+len(term) > 80 {
			_, _ = fmt.Fprintln(writer, line)
			line = continuation + term
		} else {
			line += " " + term
		}
	}
	_, _ = fmt.Fprintln(writer, line)
}

func writeHelp(writer io.Writer, command *commandDefinition, path []string) {
	writeUsage(writer, command, path)
	_, _ = fmt.Fprintln(writer)
	if len(path) == 0 {
		_, _ = fmt.Fprintln(writer, "Call Astrorder agent APIs")
		_, _ = fmt.Fprintln(writer)
	}
	if len(command.children) > 0 {
		choices := "{" + strings.Join(childNames(command), ",") + "}"
		_, _ = fmt.Fprintln(writer, "positional arguments:")
		_, _ = fmt.Fprintf(writer, "  %s\n", choices)
		for _, child := range command.children {
			if child.help != "" {
				_, _ = fmt.Fprintf(writer, "    %-20s%s\n", child.name, child.help)
			}
		}
		_, _ = fmt.Fprintln(writer)
	} else {
		positionals := make([]optionDefinition, 0)
		for _, option := range command.options {
			if option.positional {
				positionals = append(positionals, option)
			}
		}
		if len(positionals) > 0 {
			_, _ = fmt.Fprintln(writer, "positional arguments:")
			for _, option := range positionals {
				_, _ = fmt.Fprintf(writer, "  %s\n", option.metavar)
			}
			_, _ = fmt.Fprintln(writer)
		}
	}
	_, _ = fmt.Fprintln(writer, "options:")
	named := effectiveOptions(command)
	width := 0
	labels := make(map[string]string)
	for _, option := range named {
		if option.positional {
			continue
		}
		label := strings.Join(option.flags, ", ")
		if option.metavar != "" {
			label += " " + option.metavar
		}
		labels[option.name] = label
		if len(label) > width {
			width = len(label)
		}
	}
	for _, option := range named {
		if option.positional {
			continue
		}
		label := labels[option.name]
		if option.help == "" {
			_, _ = fmt.Fprintf(writer, "  %s\n", label)
		} else {
			_, _ = fmt.Fprintf(writer, "  %-*s  %s\n", width, label, option.help)
		}
	}
}

// Caller represents the unified wire protocol caller identity.
type Caller struct {
	AgentID      string `json:"agent_id"`
	ConnectionID string `json:"connection_id"`
	ProfileName  string `json:"profile_name"`
	Runtime      string `json:"runtime"`
	SessionID    string `json:"session_id"`
}

func containsWhitespace(s string) bool {
	return strings.IndexFunc(s, unicode.IsSpace) >= 0
}

func parseScheduleDelaySeconds(raw string) (int, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return 0, errors.New("--in duration cannot be empty")
	}
	// Support shorthand day suffix such as "1d" or "7d".
	if strings.HasSuffix(trimmed, "d") && !strings.ContainsAny(trimmed[:len(trimmed)-1], "hms") {
		days, err := strconv.Atoi(trimmed[:len(trimmed)-1])
		if err != nil || days <= 0 {
			return 0, fmt.Errorf("invalid --in duration %q", raw)
		}
		return days * 86400, nil
	}
	d, err := time.ParseDuration(trimmed)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("invalid --in duration %q (examples: 30s, 10m, 2h, 1h30m, 1d)", raw)
	}
	sec := int(d.Seconds())
	if sec < 5 {
		return 0, errors.New("--in duration must be at least 5s")
	}
	return sec, nil
}

func resolvePrompt(values map[string]any, config Config) (string, error) {
	if pf, ok := values["prompt_file"].(string); ok && pf != "" {
		readFile := config.ReadFile
		if readFile == nil {
			readFile = os.ReadFile
		}
		data, err := readFile(pf)
		if err != nil {
			return "", fmt.Errorf("read --prompt-file: %w", err)
		}
		if !utf8.Valid(data) {
			return "", fmt.Errorf("--prompt-file %s contains invalid UTF-8", pf)
		}
		return string(data), nil
	}
	if p, ok := values["prompt"].(string); ok {
		return p, nil
	}
	return "", nil
}

type callerConfigFile struct {
	AgentID      string `json:"agent_id"`
	ConnectionID string `json:"connection_id"`
	ProfileName  string `json:"profile_name"`
	Runtime      string `json:"runtime"`
}

func readCallerConfig(path string, readFile func(string) ([]byte, error)) (*callerConfigFile, error) {
	if readFile == nil {
		readFile = os.ReadFile
	}
	raw, err := readFile(path)
	if err != nil {
		return nil, fmt.Errorf("read caller config %s: %w", path, err)
	}
	var rawMap map[string]any
	if err := json.Unmarshal(raw, &rawMap); err != nil {
		return nil, fmt.Errorf("parse caller config %s: %w", path, err)
	}
	if _, ok := rawMap["session_id"]; ok {
		return nil, fmt.Errorf("caller config %s must not contain session_id", path)
	}
	if _, ok := rawMap["sessionid"]; ok {
		return nil, fmt.Errorf("caller config %s must not contain sessionid", path)
	}

	allowedKeys := map[string]bool{
		"agent_id":      true,
		"connection_id": true,
		"profile_name":  true,
		"runtime":       true,
	}
	for k := range rawMap {
		if !allowedKeys[k] {
			return nil, fmt.Errorf("caller config %s contains unknown field %q", path, k)
		}
	}

	cfg := &callerConfigFile{}
	for _, key := range []string{"agent_id", "connection_id", "profile_name", "runtime"} {
		v, ok := rawMap[key].(string)
		if !ok || v == "" {
			return nil, fmt.Errorf("caller config %s field %q is required and must not be empty", path, key)
		}
		if containsWhitespace(v) {
			return nil, fmt.Errorf("caller config %s field %q contains illegal whitespace: %q", path, key, v)
		}
		switch key {
		case "agent_id":
			cfg.AgentID = v
		case "connection_id":
			cfg.ConnectionID = v
		case "profile_name":
			cfg.ProfileName = v
		case "runtime":
			cfg.Runtime = v
		}
	}
	return cfg, nil
}

// findHermesCallerConfig looks up <home>/astrorder-caller.json for Hermes.
// It distinguishes unreadable/missing files (readErr) from parse or validation
// failures on a readable file (valErr) so sandboxed callers can fall back to
// their sibling skill directory only when the home file cannot be read.
func findHermesCallerConfig(envLookup EnvLookup, readFile func(string) ([]byte, error)) (cfg *callerConfigFile, readErr error, valErr error) {
	home, hasHome := envLookup("HERMES_HOME")
	hasHome = hasHome && home != ""

	var targetPath string
	var isExplicitHome bool
	if hasHome {
		targetPath = filepath.Join(home, "astrorder-caller.json")
		isExplicitHome = true
	} else {
		localAppData, ok := envLookup("LOCALAPPDATA")
		if ok && localAppData != "" {
			targetPath = filepath.Join(localAppData, "hermes", "astrorder-caller.json")
			isExplicitHome = false
		} else if userHome, homeOk := envLookup("HOME"); homeOk && userHome != "" {
			targetPath = filepath.Join(userHome, ".hermes", "astrorder-caller.json")
			isExplicitHome = false
		} else {
			return nil, nil, nil
		}
	}

	if readFile == nil {
		readFile = os.ReadFile
	}
	raw, err := readFile(targetPath)
	if err != nil {
		if os.IsNotExist(err) || errors.Is(err, os.ErrNotExist) {
			return nil, nil, nil
		}
		return nil, fmt.Errorf("read hermes caller config %s: %w", targetPath, err), nil
	}

	cfg, err = readCallerConfig(targetPath, func(string) ([]byte, error) { return raw, nil })
	if err != nil {
		return nil, nil, err
	}

	if cfg.Runtime != "hermes" {
		return nil, nil, fmt.Errorf("hermes caller config %s must have runtime \"hermes\", got %q", targetPath, cfg.Runtime)
	}

	if hermesProfile, ok := envLookup("HERMES_PROFILE"); ok && hermesProfile != "" {
		if cfg.ProfileName != hermesProfile {
			return nil, nil, fmt.Errorf("hermes caller config %s profile_name %q does not match HERMES_PROFILE %q", targetPath, cfg.ProfileName, hermesProfile)
		}
	} else if !isExplicitHome {
		if cfg.ProfileName != "default" {
			return nil, nil, fmt.Errorf("hermes caller config in default home %s must have profile_name \"default\", got %q", targetPath, cfg.ProfileName)
		}
	}

	return cfg, nil, nil
}

// findSiblingCallerConfig searches the executable's own skill directory
// (<exe_dir>/../astrorder-caller.json then <exe_dir>/astrorder-caller.json)
// so sandboxed runtimes where <home>/astrorder-caller.json is hidden or
// unmounted can still resolve the static 4-field caller binding.
func findSiblingCallerConfig(config Config, skipPath string) (*callerConfigFile, error) {
	exeFn := config.Executable
	if exeFn == nil {
		exeFn = os.Executable
	}
	exePath, err := exeFn()
	if err != nil || strings.TrimSpace(exePath) == "" {
		return nil, nil
	}
	if config.Executable == nil {
		if resolved, evalErr := filepath.EvalSymlinks(exePath); evalErr == nil && resolved != "" {
			exePath = resolved
		}
	}
	exeDir := filepath.Dir(filepath.Clean(exePath))
	candidates := []string{
		filepath.Join(filepath.Dir(exeDir), "astrorder-caller.json"),
		filepath.Join(exeDir, "astrorder-caller.json"),
	}
	readFile := config.ReadFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	cleanSkip := ""
	if skipPath != "" {
		cleanSkip = filepath.Clean(skipPath)
	}
	seen := make(map[string]bool, len(candidates))
	for _, candidate := range candidates {
		cleanCand := filepath.Clean(candidate)
		if cleanCand == "" || cleanCand == cleanSkip || seen[cleanCand] {
			continue
		}
		seen[cleanCand] = true
		raw, readErr := readFile(cleanCand)
		if readErr != nil {
			continue
		}
		cfg, parseErr := readCallerConfig(cleanCand, func(string) ([]byte, error) { return raw, nil })
		if parseErr != nil {
			return nil, parseErr
		}
		return cfg, nil
	}
	return nil, nil
}

func resolveCaller(envLookup EnvLookup, config Config) (*Caller, error) {
	configPath, hasConfig := envLookup("ASTRORDER_CALLER_CONFIG")
	if hasConfig && configPath == "" {
		return nil, errors.New("ASTRORDER_CALLER_CONFIG is set to empty string")
	}

	envAgentID, hasEnvAgentID := envLookup("ASTRORDER_CALLER_AGENT_ID")
	if hasEnvAgentID && envAgentID == "" {
		return nil, errors.New("ASTRORDER_CALLER_AGENT_ID is set to empty string")
	}
	hasEnvAgentID = hasEnvAgentID && envAgentID != ""

	envConnID, hasEnvConnID := envLookup("ASTRORDER_CALLER_CONNECTION_ID")
	if hasEnvConnID && envConnID == "" {
		return nil, errors.New("ASTRORDER_CALLER_CONNECTION_ID is set to empty string")
	}
	hasEnvConnID = hasEnvConnID && envConnID != ""

	envProfName, hasEnvProfName := envLookup("ASTRORDER_CALLER_PROFILE_NAME")
	if hasEnvProfName && envProfName == "" {
		return nil, errors.New("ASTRORDER_CALLER_PROFILE_NAME is set to empty string")
	}
	hasEnvProfName = hasEnvProfName && envProfName != ""

	envRuntime, hasEnvRuntime := envLookup("ASTRORDER_CALLER_RUNTIME")
	if hasEnvRuntime && envRuntime == "" {
		return nil, errors.New("ASTRORDER_CALLER_RUNTIME is set to empty string")
	}
	hasEnvRuntime = hasEnvRuntime && envRuntime != ""

	envSessionID, hasEnvSessionID := envLookup("ASTRORDER_CALLER_SESSION_ID")
	if hasEnvSessionID && envSessionID == "" {
		return nil, errors.New("ASTRORDER_CALLER_SESSION_ID is set to empty string")
	}
	hasEnvSessionID = hasEnvSessionID && envSessionID != ""

	hermesID, hasHermes := envLookup("HERMES_SESSION_ID")
	hasHermes = hasHermes && hermesID != ""
	codexID, hasCodex := envLookup("CODEX_THREAD_ID")
	hasCodex = hasCodex && codexID != ""
	grokID, hasGrok := envLookup("GROK_SESSION_ID")
	hasGrok = hasGrok && grokID != ""
	agyID, hasAgy := envLookup("ANTIGRAVITY_CONVERSATION_ID")
	hasAgy = hasAgy && agyID != ""

	runtimeCount := 0
	if hasHermes {
		runtimeCount++
	}
	if hasCodex {
		runtimeCount++
	}
	if hasGrok {
		runtimeCount++
	}
	if hasAgy {
		runtimeCount++
	}

	var fileCfg *callerConfigFile
	if hasConfig && configPath != "" {
		readFile := config.ReadFile
		if readFile == nil {
			readFile = os.ReadFile
		}
		raw, readErr := readFile(configPath)
		if readErr == nil {
			var err error
			fileCfg, err = readCallerConfig(configPath, func(string) ([]byte, error) { return raw, nil })
			if err != nil {
				return nil, err
			}
		} else {
			fallbackCfg, fallbackErr := findSiblingCallerConfig(config, configPath)
			if fallbackErr != nil {
				return nil, fallbackErr
			}
			if fallbackCfg == nil {
				return nil, fmt.Errorf("read caller config %s: %w", configPath, readErr)
			}
			fileCfg = fallbackCfg
		}
	} else if runtimeCount > 1 && !hasEnvRuntime {
		return nil, errors.New("multiple runtime session variables detected; ASTRORDER_CALLER_RUNTIME or explicit ASTRORDER_CALLER_CONFIG must be set")
	} else {
		var hermesReadErr error
		if runtimeCount <= 1 && (hasHermes || (hasEnvRuntime && envRuntime == "hermes")) {
			var hermesValErr error
			fileCfg, hermesReadErr, hermesValErr = findHermesCallerConfig(envLookup, config.ReadFile)
			if hermesValErr != nil {
				return nil, hermesValErr
			}
		}
		if fileCfg == nil && (!hasEnvAgentID || !hasEnvConnID || !hasEnvProfName) {
			fallbackCfg, fallbackErr := findSiblingCallerConfig(config, "")
			if fallbackErr != nil {
				return nil, fallbackErr
			}
			if fallbackCfg != nil {
				if fallbackCfg.Runtime == "hermes" {
					if hermesProfile, ok := envLookup("HERMES_PROFILE"); ok && hermesProfile != "" && fallbackCfg.ProfileName != hermesProfile {
						return nil, fmt.Errorf("hermes caller config profile_name %q does not match HERMES_PROFILE %q", fallbackCfg.ProfileName, hermesProfile)
					}
				}
				fileCfg = fallbackCfg
			} else if hermesReadErr != nil {
				return nil, hermesReadErr
			}
		} else if fileCfg == nil && hermesReadErr != nil {
			return nil, hermesReadErr
		}
	}

	if fileCfg != nil {
		if hasEnvAgentID && envAgentID != fileCfg.AgentID {
			return nil, fmt.Errorf("conflict between environment ASTRORDER_CALLER_AGENT_ID %q and caller config agent_id %q", envAgentID, fileCfg.AgentID)
		}
		if hasEnvConnID && envConnID != fileCfg.ConnectionID {
			return nil, fmt.Errorf("conflict between environment ASTRORDER_CALLER_CONNECTION_ID %q and caller config connection_id %q", envConnID, fileCfg.ConnectionID)
		}
		if hasEnvProfName && envProfName != fileCfg.ProfileName {
			return nil, fmt.Errorf("conflict between environment ASTRORDER_CALLER_PROFILE_NAME %q and caller config profile_name %q", envProfName, fileCfg.ProfileName)
		}
		if hasEnvRuntime && envRuntime != fileCfg.Runtime {
			return nil, fmt.Errorf("conflict between environment ASTRORDER_CALLER_RUNTIME %q and caller config runtime %q", envRuntime, fileCfg.Runtime)
		}
	}

	agentID := envAgentID
	if agentID == "" && fileCfg != nil {
		agentID = fileCfg.AgentID
	}
	if agentID == "" {
		return nil, errors.New("missing required environment variable ASTRORDER_CALLER_AGENT_ID (or set in ASTRORDER_CALLER_CONFIG)")
	}
	if containsWhitespace(agentID) {
		return nil, fmt.Errorf("caller agent_id contains illegal whitespace: %q", agentID)
	}

	connID := envConnID
	if connID == "" && fileCfg != nil {
		connID = fileCfg.ConnectionID
	}
	if connID == "" {
		return nil, errors.New("missing required environment variable ASTRORDER_CALLER_CONNECTION_ID (or set in ASTRORDER_CALLER_CONFIG)")
	}
	if containsWhitespace(connID) {
		return nil, fmt.Errorf("caller connection_id contains illegal whitespace: %q", connID)
	}

	profName := envProfName
	if profName == "" && fileCfg != nil {
		profName = fileCfg.ProfileName
	}
	if profName == "" {
		return nil, errors.New("missing required environment variable ASTRORDER_CALLER_PROFILE_NAME (or set in ASTRORDER_CALLER_CONFIG)")
	}
	if containsWhitespace(profName) {
		return nil, fmt.Errorf("caller profile_name contains illegal whitespace: %q", profName)
	}

	explicitRuntime := envRuntime
	if explicitRuntime == "" && fileCfg != nil {
		explicitRuntime = fileCfg.Runtime
	}
	hasExplicitRuntime := explicitRuntime != ""

	if runtimeCount > 1 && !hasExplicitRuntime {
		return nil, errors.New("multiple runtime session variables detected; ASTRORDER_CALLER_RUNTIME must be set explicitly")
	}

	var runtime string
	var autoSessionID string

	if hasExplicitRuntime {
		if containsWhitespace(explicitRuntime) {
			return nil, fmt.Errorf("caller runtime contains illegal whitespace: %q", explicitRuntime)
		}
		runtime = explicitRuntime
		switch runtime {
		case "hermes":
			if hasHermes {
				autoSessionID = hermesID
			}
		case "codex":
			if hasCodex {
				autoSessionID = codexID
			}
		case "grok":
			if hasGrok {
				autoSessionID = grokID
			}
		case "antigravity":
			if hasAgy {
				autoSessionID = agyID
			}
		default:
			// Unsupported runtime: requires explicit session ID
		}
	} else {
		if hasHermes && !hasCodex && !hasGrok && !hasAgy {
			runtime = "hermes"
			autoSessionID = hermesID
		} else if hasCodex && !hasHermes && !hasGrok && !hasAgy {
			runtime = "codex"
			autoSessionID = codexID
		} else if hasAgy && !hasHermes && !hasCodex && !hasGrok {
			runtime = "antigravity"
			autoSessionID = agyID
		} else if hasGrok && !hasHermes && !hasCodex && !hasAgy {
			return nil, errors.New("grok runtime is experimental and requires explicit ASTRORDER_CALLER_RUNTIME or caller config")
		} else {
			return nil, errors.New("cannot determine caller runtime; set ASTRORDER_CALLER_RUNTIME or ASTRORDER_CALLER_CONFIG")
		}
	}

	if autoSessionID != "" && containsWhitespace(autoSessionID) {
		return nil, fmt.Errorf("runtime %s session ID contains illegal whitespace: %q", runtime, autoSessionID)
	}

	var sessionID string
	if hasEnvSessionID {
		if containsWhitespace(envSessionID) {
			return nil, fmt.Errorf("ASTRORDER_CALLER_SESSION_ID contains illegal whitespace: %q", envSessionID)
		}
		if autoSessionID != "" && envSessionID != autoSessionID {
			return nil, fmt.Errorf("explicit session ID %q does not match runtime %s session ID %q", envSessionID, runtime, autoSessionID)
		}
		sessionID = envSessionID
	} else {
		if runtime != "hermes" && runtime != "codex" && runtime != "grok" && runtime != "antigravity" {
			return nil, fmt.Errorf("unsupported runtime %q requires explicit ASTRORDER_CALLER_SESSION_ID", runtime)
		}
		if autoSessionID == "" {
			return nil, fmt.Errorf("missing caller session ID for runtime %q", runtime)
		}
		sessionID = autoSessionID
	}

	return &Caller{
		AgentID:      agentID,
		ConnectionID: connID,
		ProfileName:  profName,
		Runtime:      runtime,
		SessionID:    sessionID,
	}, nil
}

func requiresCaller(capability string) bool {
	if strings.HasPrefix(capability, "sessions.") || strings.HasPrefix(capability, "schedules.") || strings.HasPrefix(capability, "gitlab.") || strings.HasPrefix(capability, "secrets.") || capability == "machines.dispatch" || capability == "bots.invoke" {
		return true
	}
	if strings.HasPrefix(capability, "ext.") && capability != "ext.list" {
		return true
	}
	switch capability {
	case "projects.create",
		"projects.rename",
		"projects.update",
		"swarm.telemetry.report",
		"swarm.lock.acquire",
		"swarm.lock.release",
		"swarm.sos.escalate",
		"plugins.open",
		"plugins.close":
		return true
	}
	if strings.HasPrefix(capability, "blackboard.") {
		if capability == "blackboard.components.list" || capability == "blackboard.component.schema" {
			return false
		}
		return true
	}
	if strings.HasPrefix(capability, "browser.") {
		return true
	}
	return false
}

// applyCallerScope binds session-scoped fields to the resolved caller. Omitted
// fields are filled so the server never records an "anonymous_worker"; explicit
// null, empty or non-string values are rejected instead of silently replaced.
// Lock owners and SOS workers must be the caller; plugin targets may be explicit
// because the server already routes an explicit session_key.
func applyCallerScope(capability string, payload map[string]any, caller *Caller) error {
	callerKey := caller.AgentID + "::" + caller.SessionID
	switch capability {
	case "swarm.lock.acquire", "swarm.lock.release":
		return bindCallerField(payload, "owner_key", callerKey, false)
	case "swarm.sos.escalate":
		return bindCallerField(payload, "key", callerKey, false)
	case "schedules.list", "schedules.create", "schedules.update", "schedules.delete":
		return bindCallerField(payload, "session_key", callerKey, false)
	case "plugins.open", "plugins.close":
		// The server already routes an explicit target given as agent_id +
		// session_id. Do not shadow it with the caller's session_key.
		if raw, present := payload["session_id"]; present && raw != nil {
			if _, hasKey := payload["session_key"]; !hasKey {
				return nil
			}
		}
		return bindCallerField(payload, "session_key", callerKey, true)
	}
	return nil
}

func bindCallerField(payload map[string]any, field, callerKey string, allowExplicitTarget bool) error {
	raw, present := payload[field]
	if !present {
		payload[field] = callerKey
		return nil
	}
	if raw == nil {
		return fmt.Errorf("%s must not be null", field)
	}
	value, ok := raw.(string)
	if !ok {
		return fmt.Errorf("%s must be a string", field)
	}
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s must not be empty", field)
	}
	if !allowExplicitTarget && value != callerKey {
		return fmt.Errorf("%s %q does not match configured caller %q", field, value, callerKey)
	}
	return nil
}

func injectCaller(payload map[string]any, caller *Caller) error {
	if rawCaller, ok := payload["caller"]; ok {
		if rawCaller == nil {
			return errors.New("caller in payload must not be null")
		}
		callerMap, ok := rawCaller.(map[string]any)
		if !ok {
			return errors.New("caller in payload must be an object")
		}
		checkField := func(key, expected string) error {
			if val, ok := callerMap[key]; ok {
				if s, ok := val.(string); !ok || s != expected {
					return fmt.Errorf("payload caller.%s %v does not match configured caller %q", key, val, expected)
				}
			}
			return nil
		}
		if err := checkField("agent_id", caller.AgentID); err != nil {
			return err
		}
		if err := checkField("connection_id", caller.ConnectionID); err != nil {
			return err
		}
		if err := checkField("profile_name", caller.ProfileName); err != nil {
			return err
		}
		if err := checkField("runtime", caller.Runtime); err != nil {
			return err
		}
		if err := checkField("session_id", caller.SessionID); err != nil {
			return err
		}
	}
	payload["caller"] = map[string]any{
		"agent_id":      caller.AgentID,
		"connection_id": caller.ConnectionID,
		"profile_name":  caller.ProfileName,
		"runtime":       caller.Runtime,
		"session_id":    caller.SessionID,
	}
	return nil
}

// materializeExtensionImages saves any base64-encoded image blocks returned by
// extension capabilities (e.g. desktop-control screenshot/snapshot) to local files
// and replaces `data_base64` with `saved_path` and `bytes` so Agents can inspect
// images via file tools without flooding stdout with megabytes of base64.
func materializeExtensionImages(raw json.RawMessage, values map[string]any, _ Config) (any, error) {
	if !bytes.Contains(raw, []byte(`"images"`)) {
		return raw, nil
	}
	var obj map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&obj); err != nil {
		return raw, nil
	}
	rawImages, ok := obj["images"].([]any)
	if !ok || len(rawImages) == 0 {
		return raw, nil
	}

	outputPath, _ := values["output"].(string)
	outputPath = strings.TrimSpace(outputPath)
	pluginID, _ := values["plugin_id"].(string)
	capID, _ := values["capability_id"].(string)
	stamp := time.Now().UTC().Format("20060102-150405.000")

	materialized := 0
	for idx, item := range rawImages {
		imgMap, ok := item.(map[string]any)
		if !ok {
			continue
		}
		b64Str, ok := imgMap["data_base64"].(string)
		if !ok || strings.TrimSpace(b64Str) == "" {
			continue
		}
		if cut := strings.Index(b64Str, ";base64,"); cut >= 0 {
			b64Str = b64Str[cut+8:]
		}
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64Str))
		if err != nil {
			return nil, fmt.Errorf("decode extension image[%d] base64: %w", idx, err)
		}
		mimeType, _ := imgMap["mime_type"].(string)
		ext := imageExtForMIME(mimeType)

		var targetPath string
		if outputPath != "" {
			if len(rawImages) == 1 {
				targetPath = outputPath
			} else {
				baseExt := filepath.Ext(outputPath)
				if baseExt == "" {
					targetPath = fmt.Sprintf("%s-%d%s", outputPath, idx+1, ext)
				} else {
					stem := strings.TrimSuffix(outputPath, baseExt)
					targetPath = fmt.Sprintf("%s-%d%s", stem, idx+1, baseExt)
				}
			}
			if parent := filepath.Dir(targetPath); parent != "" && parent != "." {
				if err := os.MkdirAll(parent, 0o755); err != nil {
					return nil, fmt.Errorf("create output directory for %s: %w", targetPath, err)
				}
			}
		} else {
			imgDir := filepath.Join(os.TempDir(), "astrorder-ext-images")
			if err := os.MkdirAll(imgDir, 0o700); err != nil {
				return nil, fmt.Errorf("create temp image directory: %w", err)
			}
			name := fmt.Sprintf("%s-%s-%s-%d%s",
				sanitizeFileToken(pluginID, "ext"),
				sanitizeFileToken(capID, "img"),
				stamp,
				idx+1,
				ext,
			)
			targetPath = filepath.Join(imgDir, name)
		}

		if err := os.WriteFile(targetPath, decoded, 0o600); err != nil {
			return nil, fmt.Errorf("write extension image to %s: %w", targetPath, err)
		}
		delete(imgMap, "data_base64")
		imgMap["saved_path"] = targetPath
		imgMap["bytes"] = len(decoded)
		materialized++
	}
	if materialized == 0 {
		return raw, nil
	}
	return obj, nil
}

func imageExtForMIME(mimeType string) string {
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "image/bmp":
		return ".bmp"
	default:
		return ".png"
	}
}

func sanitizeFileToken(raw, fallback string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return fallback
	}
	return b.String()
}
