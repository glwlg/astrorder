package bots

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/targetfs"
)

type targetfsEntryAlias = targetfs.Entry

func targetfsListReq(p string, depth int) targetfs.ListRequest {
	return targetfs.ListRequest{Path: p, Depth: depth}
}

// --- JSON-RPC 2.0 / MCP Protocol Types ---

type mcpRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type mcpRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *mcpRPCError    `json:"error,omitempty"`
}

type mcpToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// serveShareMCPListener accepts raw TCP connections forwarded by `tailcat <addr> 7777`
// and speaks newline-delimited JSON-RPC 2.0 MCP stdio directly on each stream.
func (s *Service) serveShareMCPListener(sh *activeBotShare) {
	for {
		conn, err := sh.mcpListener.Accept()
		if err != nil {
			return
		}
		go s.handleShareMCPConn(sh, conn)
	}
}

func (s *Service) handleShareMCPConn(sh *activeBotShare, conn net.Conn) {
	defer conn.Close()
	reader := bufio.NewReaderSize(conn, 64*1024)
	writer := bufio.NewWriterSize(conn, 64*1024)

	for {
		line, err := readBoundedLine(reader, 8<<20)
		if err != nil {
			return
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		var req mcpRPCRequest
		if unmarshalErr := json.Unmarshal([]byte(trimmed), &req); unmarshalErr != nil {
			resp := mcpRPCResponse{
				JSONRPC: "2.0",
				Error:   &mcpRPCError{Code: -32700, Message: "Parse error: invalid JSON-RPC payload"},
			}
			_ = writeMCPLine(writer, resp)
			continue
		}

		resp, hasResponse := s.dispatchMCPRequest(sh.ctx, sh, req)
		if !hasResponse {
			continue
		}
		if writeErr := writeMCPLine(writer, resp); writeErr != nil {
			return
		}
	}
}

func readBoundedLine(r *bufio.Reader, maxBytes int) (string, error) {
	var buf strings.Builder
	for {
		fragment, isPrefix, err := r.ReadLine()
		if err != nil {
			if err == io.EOF && buf.Len() > 0 {
				return buf.String(), nil
			}
			return "", err
		}
		if buf.Len()+len(fragment) > maxBytes {
			return "", errors.New("mcp frame exceeds size limit")
		}
		buf.Write(fragment)
		if !isPrefix {
			return buf.String(), nil
		}
	}
}

func writeMCPLine(w *bufio.Writer, resp mcpRPCResponse) error {
	raw, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	if _, err := w.Write(raw); err != nil {
		return err
	}
	if err := w.WriteByte('\n'); err != nil {
		return err
	}
	return w.Flush()
}

func (s *Service) dispatchMCPRequest(ctx context.Context, sh *activeBotShare, req mcpRPCRequest) (mcpRPCResponse, bool) {
	isNotification := len(req.ID) == 0 || string(req.ID) == "null"

	switch req.Method {
	case "initialize":
		var initParams struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &initParams)
		protoVer := strings.TrimSpace(initParams.ProtocolVersion)
		if protoVer == "" {
			protoVer = "2025-03-26"
		}
		return mcpRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": protoVer,
				"capabilities": map[string]any{
					"tools": map[string]any{"listChanged": false},
				},
				"serverInfo": map[string]any{
					"name":    "astrorder-bot-" + nonEmpty(sh.bot.Slug, sh.bot.ID),
					"version": "1.0.0",
				},
				"instructions": fmt.Sprintf(
					"You are connected via Tailcat temporary share to specialist Bot %q (%s). Call bot_info first if you want full capabilities, or bot_ask to send a task/question.",
					sh.bot.Name,
					nonEmpty(sh.bot.Description, sh.bot.Slug),
				),
			},
		}, true

	case "notifications/initialized", "notifications/cancelled":
		return mcpRPCResponse{}, false

	case "ping":
		return mcpRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}, !isNotification

	case "resources/list":
		return mcpRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"resources": []any{}}}, !isNotification

	case "prompts/list":
		return mcpRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"prompts": []any{}}}, !isNotification

	case "tools/list":
		return mcpRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": s.shareMCPTools(sh)},
		}, !isNotification

	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return mcpRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &mcpRPCError{Code: -32602, Message: "Invalid tools/call params"},
			}, !isNotification
		}
		resultText, isErr := s.executeShareMCPTool(ctx, sh, params.Name, params.Arguments)
		payload := map[string]any{
			"content": []map[string]any{
				{"type": "text", "text": resultText},
			},
		}
		if isErr {
			payload["isError"] = true
		}
		return mcpRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: payload}, !isNotification

	default:
		if isNotification {
			return mcpRPCResponse{}, false
		}
		return mcpRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &mcpRPCError{Code: -32601, Message: "Method not found: " + req.Method},
		}, true
	}
}

func (s *Service) shareMCPTools(sh *activeBotShare) []mcpToolDef {
	tools := []mcpToolDef{
		{
			Name:        "bot_info",
			Description: fmt.Sprintf("Get profile, skills, security mode, and remaining call quota for shared Bot %q.", sh.bot.Name),
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "bot_ask",
			Description: fmt.Sprintf("Send a task or question to specialist Bot %q. By default waits for the Bot's reply (set wait=false for long-running async jobs and poll with bot_job_status).", sh.bot.Name),
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"prompt":          map[string]any{"type": "string", "description": "Clear, self-contained task description or question for the Bot."},
					"title":           map[string]any{"type": "string", "description": "Optional short job title."},
					"wait":            map[string]any{"type": "boolean", "description": "Whether to wait for the Bot's reply (default true)."},
					"timeout_seconds": map[string]any{"type": "integer", "description": "Max wait seconds when wait=true (default 180, max 300)."},
					"attach_files":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional filenames previously uploaded via bot_upload_file."},
				},
				"required": []string{"prompt"},
			},
		},
		{
			Name:        "bot_job_status",
			Description: "Check the current execution status and latest assistant reply of a job started in this share.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"job_id": map[string]any{"type": "string", "description": "The job_id returned by bot_ask."},
				},
				"required": []string{"job_id"},
			},
		},
		{
			Name:        "bot_reply",
			Description: "Send a follow-up message in an existing job conversation started in this share.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"job_id":          map[string]any{"type": "string", "description": "The job_id returned by bot_ask."},
					"text":            map[string]any{"type": "string", "description": "Follow-up message or clarification."},
					"wait":            map[string]any{"type": "boolean", "description": "Whether to wait for the Bot's next reply (default true)."},
					"timeout_seconds": map[string]any{"type": "integer", "description": "Max wait seconds when wait=true (default 180, max 300)."},
				},
				"required": []string{"job_id", "text"},
			},
		},
	}

	if sh.allowFiles {
		tools = append(tools,
			mcpToolDef{
				Name:        "bot_upload_file",
				Description: "Upload an input file (UTF-8 text or base64, max 5 MiB) into this share's isolated inbox directory so you can reference it in bot_ask(attach_files).",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"filename":       map[string]any{"type": "string", "description": "File name (e.g. spec.md or data.json)."},
						"content":        map[string]any{"type": "string", "description": "UTF-8 text file content."},
						"content_base64": map[string]any{"type": "string", "description": "Base64-encoded binary content (used instead of content)."},
					},
					"required": []string{"filename"},
				},
			},
			mcpToolDef{
				Name:        "bot_list_artifacts",
				Description: "List files available in this share's isolated inbox and output directories.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"job_id": map[string]any{"type": "string", "description": "Optional job_id to include that job's inbox/output files."},
					},
				},
			},
			mcpToolDef{
				Name:        "bot_read_artifact",
				Description: "Read a file from this share's isolated inbox or output directory (max 5 MiB).",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path": map[string]any{"type": "string", "description": "Relative path returned by bot_list_artifacts (e.g. output/job-.../report.md)."},
					},
					"required": []string{"path"},
				},
			},
		)
	}
	return tools
}

func (s *Service) executeShareMCPTool(ctx context.Context, sh *activeBotShare, name string, args map[string]any) (string, bool) {
	if args == nil {
		args = map[string]any{}
	}
	toJSON := func(v any) (string, bool) {
		raw, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return err.Error(), true
		}
		return string(raw), false
	}

	switch name {
	case "bot_info":
		return toJSON(s.buildSharePublicInfo(sh))

	case "bot_ask":
		in := shareAskInput{
			Prompt: argString(args, "prompt"),
			Title:  argString(args, "title"),
		}
		if w, ok := args["wait"].(bool); ok {
			in.Wait = &w
		}
		if t, ok := argInt(args, "timeout_seconds"); ok {
			in.TimeoutSeconds = t
		}
		if rawFiles, ok := args["attach_files"].([]any); ok {
			for _, item := range rawFiles {
				if fn, ok := item.(string); ok && strings.TrimSpace(fn) != "" {
					in.AttachFiles = append(in.AttachFiles, strings.TrimSpace(fn))
				}
			}
		}
		res, err := s.runShareAsk(ctx, sh, in)
		if err != nil {
			return err.Error(), true
		}
		return toJSON(res)

	case "bot_job_status":
		res, err := s.getShareJob(ctx, sh, argString(args, "job_id"))
		if err != nil {
			return err.Error(), true
		}
		return toJSON(res)

	case "bot_reply":
		var waitPtr *bool
		if w, ok := args["wait"].(bool); ok {
			waitPtr = &w
		}
		timeoutSec, _ := argInt(args, "timeout_seconds")
		res, err := s.replyShareJob(ctx, sh, argString(args, "job_id"), argString(args, "text"), waitPtr, timeoutSec)
		if err != nil {
			return err.Error(), true
		}
		return toJSON(res)

	case "bot_upload_file":
		uploaded, err := s.uploadShareFile(ctx, sh, argString(args, "filename"), argString(args, "content"), argString(args, "content_base64"))
		if err != nil {
			return err.Error(), true
		}
		return toJSON(map[string]any{
			"ok":       true,
			"filename": uploaded.Name,
			"size":     uploaded.Size,
			"hint":     fmt.Sprintf("已上传至隔离 inbox，可在 bot_ask 中传入 attach_files: [%q]", uploaded.Name),
		})

	case "bot_list_artifacts":
		items, err := s.listShareArtifacts(ctx, sh, argString(args, "job_id"))
		if err != nil {
			return err.Error(), true
		}
		return toJSON(map[string]any{"items": items})

	case "bot_read_artifact":
		fileName, content, isB64, err := s.readShareArtifact(ctx, sh, argString(args, "path"))
		if err != nil {
			return err.Error(), true
		}
		return toJSON(map[string]any{
			"name":           fileName,
			"encoding":       map[bool]string{true: "base64", false: "utf-8"}[isB64],
			"content":        content,
		})

	default:
		return "Unknown tool: " + name, true
	}
}

func (s *Service) buildSharePublicInfo(sh *activeBotShare) map[string]any {
	skills := make([]map[string]string, 0, len(sh.skills))
	for _, sk := range sh.skills {
		skills = append(skills, map[string]string{
			"slug":        sk.Slug,
			"name":        sk.Name,
			"description": sk.Description,
		})
	}
	sh.mu.RLock()
	used := sh.callCount
	sh.mu.RUnlock()

	info := map[string]any{
		"share_id":        sh.id,
		"recipient":       sh.recipient,
		"name":            sh.bot.Name,
		"slug":            nonEmpty(sh.bot.Slug, sh.bot.ID),
		"description":     sh.bot.Description,
		"skills":          skills,
		"security_mode":   sh.securityMode,
		"security_label":  shareSecurityLabel(sh.securityMode),
		"allow_files":     sh.allowFiles,
		"call_count":      used,
		"max_calls":       sh.maxCalls,
		"remaining_calls": sh.remainingCallsText(),
		"note":            sh.note,
		"started_at":      sh.startedAt.Format(time.RFC3339),
	}
	if !sh.expiresAt.IsZero() {
		info["expires_at"] = sh.expiresAt.Format(time.RFC3339)
	}
	return info
}

// --- Isolated Single-Bot HTTP Handler (Virtual Port 80 via Tailcat) ---

func (s *Service) newShareHTTPHandler(sh *activeBotShare) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Accept, Mcp-Session-Id")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if sh.isExpired() {
			s.shares.stopExact(sh.id)
			writeJSONError(w, http.StatusGone, "此临时分享已过期")
			return
		}

		clean := strings.TrimRight(r.URL.Path, "/")
		if clean == "" {
			clean = "/"
		}

		switch {
		case clean == "/" && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, renderShareLandingHTML(sh))

		case clean == "/SKILL.md" && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
			_, _ = io.WriteString(w, buildShareSkillMarkdown(sh))

		case clean == "/mcp" && r.Method == http.MethodPost:
			var rpcReq mcpRPCRequest
			if err := decodeShareJSON(w, r, &rpcReq); err != nil {
				writeJSON(w, http.StatusBadRequest, mcpRPCResponse{
					JSONRPC: "2.0",
					Error:   &mcpRPCError{Code: -32700, Message: "Invalid JSON-RPC body"},
				})
				return
			}
			resp, hasResp := s.dispatchMCPRequest(r.Context(), sh, rpcReq)
			if !hasResp {
				w.WriteHeader(http.StatusAccepted)
				return
			}
			writeJSON(w, http.StatusOK, resp)

		case clean == "/api/info" && r.Method == http.MethodGet:
			writeJSON(w, http.StatusOK, s.buildSharePublicInfo(sh))

		case clean == "/api/ask" && r.Method == http.MethodPost:
			var in shareAskInput
			if err := decodeShareJSON(w, r, &in); err != nil {
				writeJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			res, err := s.runShareAsk(r.Context(), sh, in)
			if err != nil {
				writeServiceError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, res)

		case strings.HasPrefix(clean, "/api/jobs/"):
			rest := strings.TrimPrefix(clean, "/api/jobs/")
			parts := strings.Split(rest, "/")
			jobID := parts[0]
			if len(parts) == 1 && r.Method == http.MethodGet {
				res, err := s.getShareJob(r.Context(), sh, jobID)
				if err != nil {
					writeServiceError(w, err)
					return
				}
				writeJSON(w, http.StatusOK, res)
				return
			}
			if len(parts) == 2 && parts[1] == "reply" && r.Method == http.MethodPost {
				var body struct {
					Text           string `json:"text"`
					Wait           *bool  `json:"wait,omitempty"`
					TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
				}
				if err := decodeShareJSON(w, r, &body); err != nil {
					writeJSONError(w, http.StatusBadRequest, err.Error())
					return
				}
				res, err := s.replyShareJob(r.Context(), sh, jobID, body.Text, body.Wait, body.TimeoutSeconds)
				if err != nil {
					writeServiceError(w, err)
					return
				}
				writeJSON(w, http.StatusOK, res)
				return
			}
			writeJSONError(w, http.StatusNotFound, "Not Found")

		case clean == "/api/files/upload" && r.Method == http.MethodPost:
			var body struct {
				Filename      string `json:"filename"`
				Content       string `json:"content"`
				ContentBase64 string `json:"content_base64"`
			}
			if err := decodeShareJSON(w, r, &body); err != nil {
				writeJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			uploaded, err := s.uploadShareFile(r.Context(), sh, body.Filename, body.Content, body.ContentBase64)
			if err != nil {
				writeServiceError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "file": uploaded})

		case clean == "/api/files/list" && r.Method == http.MethodGet:
			items, err := s.listShareArtifacts(r.Context(), sh, r.URL.Query().Get("job_id"))
			if err != nil {
				writeServiceError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"items": items})

		case clean == "/api/files/read" && r.Method == http.MethodGet:
			name, content, isB64, err := s.readShareArtifact(r.Context(), sh, r.URL.Query().Get("path"))
			if err != nil {
				writeServiceError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"name":     name,
				"encoding": map[bool]string{true: "base64", false: "utf-8"}[isB64],
				"content":  content,
			})

		default:
			writeJSONError(w, http.StatusNotFound, "Not Found")
		}
	})
}

func renderShareLandingHTML(sh *activeBotShare) string {
	botName := html.EscapeString(sh.bot.Name)
	botDesc := html.EscapeString(nonEmpty(sh.bot.Description, "通过 Tailcat 点对点临时共享的专才 Bot"))
	secLabel := html.EscapeString(shareSecurityLabel(sh.securityMode))
	recipientPart := ""
	if sh.recipient != "" {
		recipientPart = "专属接收方：" + html.EscapeString(sh.recipient) + " · "
	}
	return fmt.Sprintf(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<title>%s · Tailcat 点对点共享 Bot</title>
<style>
  body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif; margin: 0; background: #f7f8fa; color: #18181b; }
  .wrap { max-width: 760px; margin: 28px auto; padding: 0 16px; }
  .card { background: #fff; border: 1px solid #e4e4e7; border-radius: 12px; padding: 18px 20px; margin-bottom: 14px; }
  h1 { margin: 0 0 6px; font-size: 18px; }
  .muted { color: #71717a; font-size: 13px; }
  textarea { width: 100%%; box-sizing: border-box; min-height: 96px; padding: 10px 12px; border: 1px solid #d4d4d8; border-radius: 8px; font: inherit; }
  button { margin-top: 10px; padding: 8px 16px; border: 0; border-radius: 8px; background: #4f46e5; color: #fff; font-weight: 600; cursor: pointer; }
  button:disabled { opacity: 0.6; cursor: not-allowed; }
  pre { background: #18181b; color: #f4f4f5; padding: 12px; border-radius: 8px; overflow-x: auto; white-space: pre-wrap; font-size: 13px; }
</style>
</head>
<body>
<div class="wrap">
  <div class="card">
    <h1>%s</h1>
    <div class="muted">%s%s · 权限：%s · <a href="/SKILL.md">查看 Agent 接入文档 (SKILL.md)</a></div>
  </div>
  <div class="card">
    <textarea id="prompt" placeholder="输入你想向该 Bot 提问或派发的任务…"></textarea>
    <div><button id="send">发送给 Bot</button></div>
  </div>
  <div class="card" id="outCard" style="display:none">
    <div class="muted" id="meta"></div>
    <pre id="reply"></pre>
  </div>
</div>
<script>
const btn = document.getElementById('send');
const ta = document.getElementById('prompt');
const outCard = document.getElementById('outCard');
const meta = document.getElementById('meta');
const reply = document.getElementById('reply');
let currentJobId = '';
btn.onclick = async () => {
  const text = ta.value.trim();
  if (!text) return;
  btn.disabled = true;
  outCard.style.display = 'block';
  meta.textContent = 'Bot 正在处理中…';
  try {
    const url = currentJobId ? '/api/jobs/' + encodeURIComponent(currentJobId) + '/reply' : '/api/ask';
    const body = currentJobId ? { text, wait: true } : { prompt: text, wait: true };
    const resp = await fetch(url, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
    const data = await resp.json();
    if (!resp.ok) throw new Error(data.detail || ('HTTP ' + resp.status));
    if (data.job_id) currentJobId = data.job_id;
    meta.textContent = 'Job: ' + (data.job_id || '') + ' · 状态: ' + (data.status || '') + ' · ' + (data.remaining_calls || '');
    reply.textContent = data.reply || data.message || JSON.stringify(data, null, 2);
    ta.value = '';
  } catch (err) {
    meta.textContent = '调用失败';
    reply.textContent = err.message || String(err);
  } finally {
    btn.disabled = false;
  }
};
</script>
</body>
</html>`, botName, botName, recipientPart, botDesc, secLabel)
}

func decodeShareJSON(w http.ResponseWriter, r *http.Request, out any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20))
	return dec.Decode(out)
}

func argString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if ok {
		return s
	}
	return fmt.Sprint(v)
}

func argInt(m map[string]any, key string) (int, bool) {
	if m == nil {
		return 0, false
	}
	switch v := m[key].(type) {
	case float64:
		return int(v), true
	case int:
		return v, true
	case int64:
		return int(v), true
	case json.Number:
		i, err := v.Int64()
		return int(i), err == nil
	default:
		return 0, false
	}
}
