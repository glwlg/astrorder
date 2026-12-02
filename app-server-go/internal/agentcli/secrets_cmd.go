package agentcli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"astrorder.dev/app-server/internal/secrets"
)

func buildSecretsCommand() *commandDefinition {
	secretsList := &commandDefinition{
		name: "list",
		help: "List secrets authorized for this Specialist Bot (metadata & placeholders only)",
		capability: func(map[string]any, Config) (string, map[string]any, error) {
			return "secrets.list", map[string]any{}, nil
		},
	}

	secretsToken := &commandDefinition{
		name: "token",
		help: "Exchange a bound secret for a short-lived upstream token via its configured token_exchange rule",
		options: []optionDefinition{
			{name: "alias", flags: []string{"--alias", "-a"}, metavar: "ALIAS", kind: kindString, required: true, help: "Authorized secret alias"},
			{name: "force_refresh", flags: []string{"--force-refresh"}, metavar: "BOOL", kind: kindString, help: "Force bypass token cache (true/false)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{
				"alias": strings.TrimSpace(values["alias"].(string)),
			}
			if raw, ok := values["force_refresh"].(string); ok && strings.TrimSpace(raw) != "" {
				v := strings.ToLower(strings.TrimSpace(raw))
				payload["force_refresh"] = v == "true" || v == "1" || v == "yes"
			}
			return "secrets.token", payload, nil
		},
	}

	secretsGatewayURL := &commandDefinition{
		name: "gateway-url",
		help: "Mint an ephemeral local reverse proxy base URL for SDKs (zero plaintext secret exposure)",
		options: []optionDefinition{
			{name: "alias", flags: []string{"--alias", "-a"}, metavar: "ALIAS", kind: kindString, required: true, help: "Authorized secret alias"},
			{name: "upstream", flags: []string{"--upstream"}, metavar: "URL", kind: kindString, help: "Upstream HTTPS base URL (defaults to first allowlisted host)"},
			{name: "auth", flags: []string{"--auth"}, metavar: "MODE", kind: kindString, help: "Automatic auth injection: none | bearer | token"},
			{name: "ttl", flags: []string{"--ttl"}, metavar: "SECONDS", kind: kindInteger, help: "Grant TTL in seconds (default 900, max 3600)"},
		},
		capability: func(values map[string]any, _ Config) (string, map[string]any, error) {
			payload := map[string]any{
				"alias": strings.TrimSpace(values["alias"].(string)),
			}
			if s, ok := values["upstream"].(string); ok && strings.TrimSpace(s) != "" {
				payload["upstream_base_url"] = strings.TrimSpace(s)
			}
			if s, ok := values["auth"].(string); ok && strings.TrimSpace(s) != "" {
				payload["auth_mode"] = strings.TrimSpace(s)
			}
			if ttl, ok := values["ttl"].(int); ok && ttl > 0 {
				payload["ttl_seconds"] = ttl
			}
			return "secrets.gateway", payload, nil
		},
	}

	secretsHTTP := &commandDefinition{
		name: "http",
		help: "Execute a zero-exposure proxied HTTP request with {{secret:field}} substitution, optional auth, and multipart upload",
		options: []optionDefinition{
			{name: "alias", flags: []string{"--alias", "-a"}, metavar: "ALIAS", kind: kindString, required: true, help: "Authorized secret alias"},
			{name: "url", flags: []string{"--url"}, metavar: "URL", kind: kindString, required: true, help: "Target HTTPS URL (must match secret allowed_hosts)"},
			{name: "method", flags: []string{"--method", "-X"}, metavar: "METHOD", kind: kindString, help: "HTTP method (GET, POST, PUT, PATCH, DELETE; default GET)"},
			{name: "auth", flags: []string{"--auth"}, metavar: "MODE", kind: kindString, help: "Automatic auth injection: none | bearer | token"},
			{name: "header", flags: []string{"--header", "-H"}, metavar: "KEY:VALUE", kind: kindString, repeatable: true, help: "HTTP header (repeatable, supports {{secret:field}})"},
			{name: "query", flags: []string{"--query", "-q"}, metavar: "KEY=VALUE", kind: kindString, repeatable: true, help: "Query parameter (repeatable, supports {{secret:field}})"},
			{name: "body", flags: []string{"--body", "-d"}, metavar: "BODY", kind: kindString, help: "UTF-8 request body (supports {{secret:field}})"},
			{name: "body_file", flags: []string{"--body-file"}, metavar: "PATH", kind: kindString, help: "Read UTF-8 request body from file"},
			{name: "multipart_field", flags: []string{"--multipart-field"}, metavar: "KEY=VALUE", kind: kindString, repeatable: true, help: "Multipart form text field (repeatable)"},
			{name: "multipart_file", flags: []string{"--multipart-file"}, metavar: "FIELD=@PATH", kind: kindString, repeatable: true, help: "Multipart upload file, e.g. media=@cover.jpg (repeatable)"},
			{name: "timeout", flags: []string{"--timeout"}, metavar: "SECONDS", kind: kindInteger, help: "Request timeout in seconds (default 45, max 180)"},
		},
		capability: func(values map[string]any, config Config) (string, map[string]any, error) {
			readFn := config.ReadFile
			if readFn == nil {
				readFn = os.ReadFile
			}
			payload := map[string]any{
				"alias": strings.TrimSpace(values["alias"].(string)),
				"url":   strings.TrimSpace(values["url"].(string)),
			}
			if m, ok := values["method"].(string); ok && strings.TrimSpace(m) != "" {
				payload["method"] = strings.ToUpper(strings.TrimSpace(m))
			}
			if a, ok := values["auth"].(string); ok && strings.TrimSpace(a) != "" {
				payload["auth_mode"] = strings.TrimSpace(a)
			}
			if t, ok := values["timeout"].(int); ok && t > 0 {
				payload["timeout_seconds"] = t
			}
			if headers, ok := values["header"].([]string); ok && len(headers) > 0 {
				hMap := make(map[string]string, len(headers))
				for _, entry := range headers {
					k, v, hasColon := strings.Cut(entry, ":")
					k = strings.TrimSpace(k)
					if !hasColon || k == "" {
						return "", nil, fmt.Errorf("invalid --header %q: expected Key: Value", entry)
					}
					hMap[k] = strings.TrimSpace(v)
				}
				payload["headers"] = hMap
			}
			if queries, ok := values["query"].([]string); ok && len(queries) > 0 {
				qMap := make(map[string]string, len(queries))
				for _, entry := range queries {
					k, v, hasEq := strings.Cut(entry, "=")
					k = strings.TrimSpace(k)
					if !hasEq || k == "" {
						return "", nil, fmt.Errorf("invalid --query %q: expected key=value", entry)
					}
					qMap[k] = v
				}
				payload["query"] = qMap
			}
			hasBody := values["body"] != nil
			hasBodyFile := values["body_file"] != nil
			if hasBody && hasBodyFile {
				return "", nil, errors.New("cannot provide both --body and --body-file")
			}
			if hasBodyFile {
				raw, err := readFn(strings.TrimSpace(values["body_file"].(string)))
				if err != nil {
					return "", nil, fmt.Errorf("read --body-file: %w", err)
				}
				payload["body"] = string(raw)
			} else if hasBody {
				payload["body"] = values["body"].(string)
			}
			if mFields, ok := values["multipart_field"].([]string); ok && len(mFields) > 0 {
				mf := make(map[string]string, len(mFields))
				for _, entry := range mFields {
					k, v, hasEq := strings.Cut(entry, "=")
					k = strings.TrimSpace(k)
					if !hasEq || k == "" {
						return "", nil, fmt.Errorf("invalid --multipart-field %q: expected key=value", entry)
					}
					mf[k] = v
				}
				payload["multipart_fields"] = mf
			}
			if mFiles, ok := values["multipart_file"].([]string); ok && len(mFiles) > 0 {
				parts := make([]map[string]any, 0, len(mFiles))
				for _, entry := range mFiles {
					field, rawPath, hasEq := strings.Cut(entry, "=")
					field = strings.TrimSpace(field)
					rawPath = strings.TrimPrefix(strings.TrimSpace(rawPath), "@")
					if !hasEq || field == "" || rawPath == "" {
						return "", nil, fmt.Errorf("invalid --multipart-file %q: expected field=@path", entry)
					}
					raw, err := readFn(rawPath)
					if err != nil {
						return "", nil, fmt.Errorf("read --multipart-file %s: %w", rawPath, err)
					}
					ct := mime.TypeByExtension(filepath.Ext(rawPath))
					parts = append(parts, map[string]any{
						"field":          field,
						"filename":       filepath.Base(rawPath),
						"content_type":   ct,
						"content_base64": base64.StdEncoding.EncodeToString(raw),
					})
				}
				payload["multipart_files"] = parts
			}
			return "secrets.http", payload, nil
		},
	}

	secretsExec := &commandDefinition{
		name: "exec",
		help: "Run a child command with scoped secret env vars (L2 opt-in only) and real-time stdout/stderr redaction: secrets exec --alias <ALIAS> -- <CMD> [ARGS...]",
		options: []optionDefinition{
			{name: "alias", flags: []string{"--alias", "-a"}, metavar: "ALIAS", kind: kindString, required: true, repeatable: true, help: "Authorized secret alias (repeatable)"},
		},
		capability: func(_ map[string]any, _ Config) (string, map[string]any, error) {
			return "", nil, errors.New("usage: astrorder-agent secrets exec --alias <ALIAS> -- <COMMAND> [ARGS...]")
		},
	}

	return &commandDefinition{
		name: "secrets",
		help: "Access Specialist Bot secrets securely without plaintext exposure (list, http, token, gateway-url, exec)",
		children: []*commandDefinition{
			secretsList,
			secretsHTTP,
			secretsToken,
			secretsGatewayURL,
			secretsExec,
		},
	}
}

// tryRunSecretsExec handles `astrorder-agent secrets exec --alias <alias> [--alias <alias2>] -- <cmd> [args...]`.
// Returns (handled, exitCode).
func tryRunSecretsExec(ctx context.Context, args []string, in io.Reader, out, errWriter io.Writer, envLookup EnvLookup, config Config) (bool, int) {
	if len(args) < 2 || args[0] != "secrets" || args[1] != "exec" {
		return false, 0
	}
	rest := args[2:]
	for _, a := range rest {
		if a == "-h" || a == "--help" {
			return false, 0
		}
		if a == "--" {
			break
		}
	}

	sepIdx := -1
	for i, a := range rest {
		if a == "--" {
			sepIdx = i
			break
		}
	}
	if sepIdx < 0 || sepIdx+1 >= len(rest) {
		return false, 0
	}

	flagPart := rest[:sepIdx]
	cmdPart := rest[sepIdx+1:]
	var aliases []string
	for i := 0; i < len(flagPart); i++ {
		tok := flagPart[i]
		switch {
		case tok == "--alias" || tok == "-a":
			if i+1 >= len(flagPart) {
				_, _ = fmt.Fprintln(errWriter, "secrets exec: --alias requires a value")
				return true, 2
			}
			i++
			aliases = append(aliases, strings.TrimSpace(flagPart[i]))
		case strings.HasPrefix(tok, "--alias="):
			aliases = append(aliases, strings.TrimSpace(strings.TrimPrefix(tok, "--alias=")))
		default:
			_, _ = fmt.Fprintf(errWriter, "secrets exec: unknown flag %q\n", tok)
			return true, 2
		}
	}
	if len(aliases) == 0 {
		_, _ = fmt.Fprintln(errWriter, "secrets exec: at least one --alias is required")
		return true, 2
	}

	cmdName := cmdPart[0]
	cmdArgs := cmdPart[1:]
	cmdHint := filepath.Base(cmdName)

	mergedEnv := make(map[string]string)
	var redactVals []string
	for _, alias := range aliases {
		if alias == "" {
			continue
		}
		raw, err := invoke(ctx, "secrets.exec_lease", map[string]any{
			"alias":   alias,
			"command": cmdHint,
		}, envLookup, config)
		if err != nil {
			_, _ = fmt.Fprintln(errWriter, err)
			return true, 1
		}
		var lease secrets.ExecLeaseResponse
		if err := json.Unmarshal(raw, &lease); err != nil {
			_, _ = fmt.Fprintf(errWriter, "secrets exec: decode lease failed: %v\n", err)
			return true, 1
		}
		for k, v := range lease.Env {
			mergedEnv[k] = v
		}
		redactVals = append(redactVals, lease.RedactValues...)
	}

	scrubber := secrets.NewScrubber(redactVals)
	redactedOut := scrubber.NewRedactingWriter(out)
	redactedErr := scrubber.NewRedactingWriter(errWriter)

	childEnv := os.Environ()
	for k, v := range mergedEnv {
		childEnv = append(childEnv, k+"="+v)
	}

	cmd := exec.CommandContext(ctx, cmdName, cmdArgs...)
	cmd.Env = childEnv
	cmd.Stdin = in
	cmd.Stdout = redactedOut
	cmd.Stderr = redactedErr

	runErr := cmd.Run()
	_ = redactedOut.Close()
	_ = redactedErr.Close()

	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			return true, exitErr.ExitCode()
		}
		cleanErr, _ := scrubber.ScrubString(runErr.Error())
		_, _ = fmt.Fprintf(errWriter, "secrets exec: %s\n", cleanErr)
		return true, 1
	}
	return true, 0
}
