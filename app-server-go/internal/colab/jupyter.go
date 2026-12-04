package colab

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// JupyterClient executes code and transfers files directly against a Colab runtime's
// remote Jupyter Server over standard HTTPS + WebSocket (no Python / CLI subprocess needed).
type JupyterClient struct {
	httpClient   func() *http.Client
	wsHTTPClient func() *http.Client
}

func NewJupyterClient(clientFn func() *http.Client) *JupyterClient {
	return &JupyterClient{httpClient: clientFn}
}

func (j *JupyterClient) wsClient() *http.Client {
	if j.wsHTTPClient != nil {
		if cli := j.wsHTTPClient(); cli != nil {
			return cli
		}
	}
	base := j.httpClient()
	if base == nil {
		return &http.Client{Timeout: 0}
	}
	cp := *base
	// coder/websocket requires Timeout == 0 on DialOptions.HTTPClient; timeouts are controlled via ctx.
	cp.Timeout = 0
	if tr, ok := base.Transport.(*http.Transport); ok && tr != nil {
		trCopy := tr.Clone()
		trCopy.ForceAttemptHTTP2 = false
		trCopy.TLSNextProto = make(map[string]func(string, *tls.Conn) http.RoundTripper)
		cp.Transport = trCopy
	}
	return &cp
}

func (j *JupyterClient) requestHeaders(proxyToken string) http.Header {
	h := http.Header{}
	h.Set("Accept", "application/json")
	h.Set(headerClientAgent, colabClientAgent)
	h.Set(headerProxyToken, proxyToken)
	return h
}

func (j *JupyterClient) wsRequestHeaders(proxyURL, proxyToken string) http.Header {
	h := http.Header{}
	h.Set(headerClientAgent, colabClientAgent)
	h.Set(headerProxyToken, proxyToken)
	if origin := strings.TrimRight(strings.TrimSpace(proxyURL), "/"); origin != "" {
		h.Set("Origin", origin)
	}
	return h
}

// KernelInfo describes a remote Jupyter kernel returned by /api/kernels.
type KernelInfo struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	ExecutionState string `json:"execution_state"`
	LastActivity   string `json:"last_activity"`
}

func (k KernelInfo) isBusy() bool {
	return strings.EqualFold(strings.TrimSpace(k.ExecutionState), "busy")
}

func (j *JupyterClient) GetKernel(ctx context.Context, proxyURL, proxyToken, kernelID string) (*KernelInfo, error) {
	kid := strings.TrimSpace(kernelID)
	if kid == "" {
		return nil, fmt.Errorf("%w: kernel_id is required", ErrInvalid)
	}
	checkURL := j.buildRuntimeURL(proxyURL, proxyToken, "/api/kernels/"+url.PathEscape(kid), nil)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, checkURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header = j.requestHeaders(proxyToken)
	resp, err := j.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("get kernel %s HTTP %d: %s", kid, resp.StatusCode, truncateText(string(body), 200))
	}
	var info KernelInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&info); err != nil {
		// Older/mock servers may return an empty 200 body; treat kernel as alive and idle.
		return &KernelInfo{ID: kid, ExecutionState: "idle"}, nil
	}
	if strings.TrimSpace(info.ID) == "" {
		info.ID = kid
	}
	return &info, nil
}

func (j *JupyterClient) ListKernels(ctx context.Context, proxyURL, proxyToken string) ([]KernelInfo, error) {
	listURL := j.buildRuntimeURL(proxyURL, proxyToken, "/api/kernels", nil)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header = j.requestHeaders(proxyToken)
	resp, err := j.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("list kernels HTTP %d: %s", resp.StatusCode, truncateText(string(body), 200))
	}
	var kernels []KernelInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256<<10)).Decode(&kernels); err != nil {
		return nil, err
	}
	return kernels, nil
}

func (j *JupyterClient) StartKernel(ctx context.Context, proxyURL, proxyToken string) (string, error) {
	startURL := j.buildRuntimeURL(proxyURL, proxyToken, "/api/kernels", nil)
	payload := bytes.NewBufferString(`{"name":"python3"}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, startURL, payload)
	if err != nil {
		return "", err
	}
	req.Header = j.requestHeaders(proxyToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := j.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("start remote jupyter kernel: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("start remote jupyter kernel HTTP %d: %s", resp.StatusCode, truncateText(string(body), 300))
	}
	var started struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &started); err != nil || strings.TrimSpace(started.ID) == "" {
		return "", fmt.Errorf("invalid kernel start response: %s", truncateText(string(body), 200))
	}
	return started.ID, nil
}

func (j *JupyterClient) InterruptKernel(ctx context.Context, proxyURL, proxyToken, kernelID string) error {
	kid := strings.TrimSpace(kernelID)
	if kid == "" {
		return fmt.Errorf("%w: kernel_id is required", ErrInvalid)
	}
	u := j.buildRuntimeURL(proxyURL, proxyToken, "/api/kernels/"+url.PathEscape(kid)+"/interrupt", nil)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	if err != nil {
		return err
	}
	req.Header = j.requestHeaders(proxyToken)
	resp, err := j.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("interrupt remote kernel %s: %w", kid, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("interrupt remote kernel %s HTTP %d", kid, resp.StatusCode)
	}
	return nil
}

func (j *JupyterClient) RestartKernel(ctx context.Context, proxyURL, proxyToken, kernelID string) error {
	kid := strings.TrimSpace(kernelID)
	if kid == "" {
		return fmt.Errorf("%w: kernel_id is required", ErrInvalid)
	}
	u := j.buildRuntimeURL(proxyURL, proxyToken, "/api/kernels/"+url.PathEscape(kid)+"/restart", nil)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	if err != nil {
		return err
	}
	req.Header = j.requestHeaders(proxyToken)
	resp, err := j.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("restart remote kernel %s: %w", kid, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("restart remote kernel %s HTTP %d", kid, resp.StatusCode)
	}
	return nil
}

func (j *JupyterClient) DeleteKernel(ctx context.Context, proxyURL, proxyToken, kernelID string) error {
	kid := strings.TrimSpace(kernelID)
	if kid == "" {
		return nil
	}
	u := j.buildRuntimeURL(proxyURL, proxyToken, "/api/kernels/"+url.PathEscape(kid), nil)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, u, nil)
	if err != nil {
		return err
	}
	req.Header = j.requestHeaders(proxyToken)
	resp, err := j.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}

func (j *JupyterClient) buildRuntimeURL(proxyURL, proxyToken, subPath string, extra url.Values) string {
	base := strings.TrimRight(proxyURL, "/")
	q := url.Values{}
	q.Set("authuser", "0")
	q.Set("colab-runtime-proxy-token", proxyToken)
	for k, vals := range extra {
		for _, v := range vals {
			q.Add(k, v)
		}
	}
	return base + subPath + "?" + q.Encode()
}

// EnsureKernel starts a Python3 Jupyter kernel on the remote runtime (or reuses an existing idle one).
// Busy/wedged kernels (e.g. stuck inside an interrupted drive.mount) are bypassed so execution never deadlocks.
func (j *JupyterClient) EnsureKernel(ctx context.Context, proxyURL, proxyToken, existingKernelID string) (string, error) {
	probeCtx, cancelProbe := context.WithTimeout(ctx, 15*time.Second)
	defer cancelProbe()

	if strings.TrimSpace(existingKernelID) != "" {
		if info, err := j.GetKernel(probeCtx, proxyURL, proxyToken, existingKernelID); err == nil && info != nil && !info.isBusy() {
			return info.ID, nil
		}
	}

	// Prefer an existing idle kernel to avoid spawning duplicates, skipping busy/wedged kernels.
	if kernels, err := j.ListKernels(probeCtx, proxyURL, proxyToken); err == nil {
		for _, k := range kernels {
			if strings.TrimSpace(k.ID) != "" && !k.isBusy() {
				return k.ID, nil
			}
		}
	}

	// No idle kernel available -> start a fresh Python3 kernel.
	return j.StartKernel(ctx, proxyURL, proxyToken)
}

type jupyterWireMsg struct {
	Header       map[string]any `json:"header"`
	ParentHeader map[string]any `json:"parent_header"`
	Metadata     map[string]any `json:"metadata"`
	Content      map[string]any `json:"content"`
	Buffers      []any          `json:"buffers,omitempty"`
	Channel      string         `json:"channel"`
	MsgType      string         `json:"msg_type,omitempty"`
}

// ColabRequestHandler intercepts Google Colab's custom `colab_request` kernel messages
// (such as `dfs_ephemeral` during `drive.mount`) and returns nil once ready to reply.
type ColabRequestHandler func(ctx context.Context, authType string, colabMsgID string, msg jupyterWireMsg) error

// ExecuteOptions controls kernel execution behavior.
type ExecuteOptions struct {
	AllowStdin        bool
	FreshKernel       bool
	InterruptOnCancel bool
	OnOutput          func(ExecOutput)
	OnColabRequest    ColabRequestHandler
}

// ExecuteCode streams a Python/IPython code block on the remote Colab kernel over WebSocket.
func (j *JupyterClient) ExecuteCode(
	ctx context.Context,
	proxyURL string,
	proxyToken string,
	kernelID string,
	code string,
	onOutput func(ExecOutput),
) (*ExecResponse, error) {
	return j.ExecuteCodeWithOptions(ctx, proxyURL, proxyToken, kernelID, code, ExecuteOptions{
		AllowStdin:        false,
		InterruptOnCancel: true,
		OnOutput:          onOutput,
	})
}

// ExecuteCodeWithOptions runs code with optional stdin & colab_request interception (used for Drive mount).
func (j *JupyterClient) ExecuteCodeWithOptions(
	ctx context.Context,
	proxyURL string,
	proxyToken string,
	kernelID string,
	code string,
	opts ExecuteOptions,
) (*ExecResponse, error) {
	started := time.Now()
	var (
		kid string
		err error
	)
	if opts.FreshKernel {
		kid, err = j.StartKernel(ctx, proxyURL, proxyToken)
	} else {
		kid, err = j.EnsureKernel(ctx, proxyURL, proxyToken, kernelID)
	}
	if err != nil {
		return nil, err
	}

	// Jupyter Server's ZMQChannelsWebsocketConnection routes shell replies (execute_reply) and
	// stdin prompts (input_request / colab_request) strictly by matching query ?session_id= against
	// message header.session. Always generate sessionID first and attach it to the WebSocket URL.
	msgID := randomHex(12)
	sessionID := randomHex(12)
	wsURL, err := toWebSocketURL(j.buildRuntimeURL(
		proxyURL,
		proxyToken,
		"/api/kernels/"+url.PathEscape(kid)+"/channels",
		url.Values{"session_id": {sessionID}},
	))
	if err != nil {
		return nil, err
	}

	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPClient: j.wsClient(),
		HTTPHeader: j.wsRequestHeaders(proxyURL, proxyToken),
	})
	if err != nil {
		return nil, fmt.Errorf("dial jupyter kernel websocket (kernel=%s): %w", kid, err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "done")
	conn.SetReadLimit(16 << 20)

	reqMsg := jupyterWireMsg{
		Header: map[string]any{
			"msg_id":   msgID,
			"username": "astrorder",
			"session":  sessionID,
			"date":     time.Now().UTC().Format(time.RFC3339Nano),
			"msg_type": "execute_request",
			"version":  "5.3",
		},
		ParentHeader: map[string]any{},
		Metadata:     map[string]any{},
		Content: map[string]any{
			"code":             code,
			"silent":           false,
			"store_history":    true,
			"user_expressions": map[string]any{},
			"allow_stdin":      opts.AllowStdin,
			"stop_on_error":    true,
		},
		Buffers: []any{},
		Channel: "shell",
		MsgType: "execute_request",
	}
	encoded, err := json.Marshal(reqMsg)
	if err != nil {
		return nil, err
	}
	if err := conn.Write(ctx, websocket.MessageText, encoded); err != nil {
		return nil, fmt.Errorf("send execute_request (kernel=%s): %w", kid, err)
	}

	var (
		stdoutBuf     strings.Builder
		stderrBuf     strings.Builder
		outputs       []ExecOutput
		execOK        = true
		errText       string
		gotReply      bool
		gotIdle       bool
		framesSeen    int
		matchedFrames int
		lastMsgType   string
	)

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			if gotReply {
				break
			}
			// Best-effort interrupt if the caller canceled or timed out mid-execution so a stuck
			// command (e.g. drive.mount) does not leave the remote kernel wedged indefinitely.
			if opts.InterruptOnCancel && ctx.Err() != nil {
				intCtx, cancelInt := context.WithTimeout(context.Background(), 4*time.Second)
				_ = j.InterruptKernel(intCtx, proxyURL, proxyToken, kid)
				cancelInt()
			}
			diagErr := fmt.Errorf(
				"websocket read interrupted (kernel=%s, frames=%d, matched=%d, last=%s, got_reply=%v, got_idle=%v): %w",
				kid, framesSeen, matchedFrames, lastMsgType, gotReply, gotIdle, err,
			)
			return &ExecResponse{
				KernelID:   kid,
				OK:         false,
				Stdout:     stdoutBuf.String(),
				Stderr:     stderrBuf.String(),
				ErrorText:  diagErr.Error(),
				DurationMS: time.Since(started).Milliseconds(),
				Outputs:    outputs,
			}, diagErr
		}
		framesSeen++

		var msg jupyterWireMsg
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		msgType, _ := msg.Header["msg_type"].(string)
		if msgType == "" {
			msgType = msg.MsgType
		}
		lastMsgType = msgType
		parentID, _ := msg.ParentHeader["msg_id"].(string)
		if parentID != msgID && !(msgType == "colab_request" && opts.OnColabRequest != nil) {
			continue
		}
		matchedFrames++

		switch msgType {
		case "colab_request":
			var rawColabMsgID any = ""
			colabMsgID := ""
			if idVal, ok := msg.Metadata["colab_msg_id"]; ok {
				rawColabMsgID = idVal
				colabMsgID = fmt.Sprint(idVal)
			}
			authType := ""
			if reqObj, ok := msg.Content["request"].(map[string]any); ok {
				authType, _ = reqObj["authType"].(string)
			}
			var hookErr error
			if opts.OnColabRequest != nil {
				if hookErr = opts.OnColabRequest(ctx, authType, colabMsgID, msg); hookErr != nil {
					stderrBuf.WriteString(hookErr.Error() + "\n")
				}
			}
			// Preserve the exact JSON type of colab_msg_id (int vs string) so google.colab._message
			// matches the reply cleanly, and include error string if propagation failed.
			replyValue := map[string]any{
				"type":         "colab_reply",
				"colab_msg_id": rawColabMsgID,
				"data":         map[string]any{},
			}
			if hookErr != nil {
				replyValue["error"] = hookErr.Error()
			}
			reply := jupyterWireMsg{
				Header: map[string]any{
					"msg_id":   randomHex(12),
					"username": "astrorder",
					"session":  sessionID,
					"date":     time.Now().UTC().Format(time.RFC3339Nano),
					"msg_type": "input_reply",
					"version":  "5.3",
				},
				ParentHeader: msg.Header,
				Metadata:     map[string]any{},
				Content: map[string]any{
					"value": replyValue,
				},
				Buffers: []any{},
				Channel: "stdin",
				MsgType: "input_reply",
			}
			if replyBytes, mErr := json.Marshal(reply); mErr == nil {
				_ = conn.Write(ctx, websocket.MessageText, replyBytes)
			}

		case "stream":
			name, _ := msg.Content["name"].(string)
			text, _ := msg.Content["text"].(string)
			if name == "stderr" {
				stderrBuf.WriteString(text)
			} else {
				stdoutBuf.WriteString(text)
			}
			out := ExecOutput{Type: "stream", Name: name, Text: text}
			outputs = append(outputs, out)
			if opts.OnOutput != nil {
				opts.OnOutput(out)
			}

		case "execute_result", "display_data":
			if dataMap, ok := msg.Content["data"].(map[string]any); ok {
				if plain, ok := dataMap["text/plain"].(string); ok && plain != "" {
					stdoutBuf.WriteString(plain)
					if !strings.HasSuffix(plain, "\n") {
						stdoutBuf.WriteByte('\n')
					}
					out := ExecOutput{Type: msgType, Text: plain}
					outputs = append(outputs, out)
					if opts.OnOutput != nil {
						opts.OnOutput(out)
					}
				}
			}

		case "error":
			execOK = false
			ename, _ := msg.Content["ename"].(string)
			evalue, _ := msg.Content["evalue"].(string)
			tb := toStringSlice(msg.Content["traceback"])
			errText = strings.TrimSpace(ename + ": " + evalue)
			stderrBuf.WriteString(errText + "\n")
			out := ExecOutput{Type: "error", ErrorName: ename, ErrorVal: evalue, Traceback: tb}
			outputs = append(outputs, out)
			if opts.OnOutput != nil {
				opts.OnOutput(out)
			}

		case "execute_reply":
			gotReply = true
			status, _ := msg.Content["status"].(string)
			if status == "error" {
				execOK = false
				if errText == "" {
					ename, _ := msg.Content["ename"].(string)
					evalue, _ := msg.Content["evalue"].(string)
					errText = strings.TrimSpace(ename + ": " + evalue)
				}
			}

		case "status":
			if execState, _ := msg.Content["execution_state"].(string); execState == "idle" {
				gotIdle = true
			}
		}

		if gotReply && gotIdle {
			break
		}
	}

	return &ExecResponse{
		KernelID:   kid,
		OK:         execOK,
		Stdout:     stdoutBuf.String(),
		Stderr:     stderrBuf.String(),
		ErrorText:  errText,
		DurationMS: time.Since(started).Milliseconds(),
		Outputs:    outputs,
	}, nil
}

// DriveMountSummary describes the mounted Google Drive persistent model cache layout.
type DriveMountSummary struct {
	Mounted      bool              `json:"mounted"`
	MountPath    string            `json:"mount_path"`
	CachePath    string            `json:"cache_path"`
	TotalSizeGB  float64           `json:"total_size_gb"`
	CachedModels []DriveModelEntry `json:"cached_models,omitempty"`
	KernelID     string            `json:"kernel_id,omitempty"`
}

// MountDriveAndSetupCache mounts Google Drive at /content/drive, links HuggingFace / PyTorch /
// ModelScope / MiniMax H3 caches into the persistent Drive folder, sets kernel env vars, and
// inventories cached models so large weights are downloaded once and reused across GPU sessions.
func (j *JupyterClient) MountDriveAndSetupCache(
	ctx context.Context,
	proxyURL string,
	proxyToken string,
	kernelID string,
	driveCacheSubdir string,
	onColabRequest ColabRequestHandler,
) (*DriveMountSummary, error) {
	mountRoot := "/content/drive"
	relCache := strings.TrimLeft(strings.TrimSpace(driveCacheSubdir), "/")
	if relCache == "" {
		relCache = "MyDrive/astrorder-models"
	}
	if !strings.HasPrefix(relCache, "MyDrive") && !strings.HasPrefix(relCache, "Shareddrives") {
		relCache = "MyDrive/" + relCache
	}
	fullCachePath := mountRoot + "/" + relCache

	code := fmt.Sprintf(`import json, os, shutil, pathlib
from google.colab import drive

mount_root = %q
cache_root = %q

if not os.path.ismount(mount_root) and not os.path.isdir(os.path.join(mount_root, "MyDrive")):
    drive.mount(mount_root, timeout_ms=600000)

subfolders = ["hf", "torch", "modelscope", "minimax-h3", "outputs"]
for sub in subfolders:
    os.makedirs(os.path.join(cache_root, sub), exist_ok=True)

env_map = {
    "ASTRORDER_MODEL_CACHE": cache_root,
    "HF_HOME": os.path.join(cache_root, "hf"),
    "HUGGINGFACE_HUB_CACHE": os.path.join(cache_root, "hf", "hub"),
    "TRANSFORMERS_CACHE": os.path.join(cache_root, "hf", "hub"),
    "DIFFUSERS_CACHE": os.path.join(cache_root, "hf", "diffusers"),
    "TORCH_HOME": os.path.join(cache_root, "torch"),
    "MODELSCOPE_CACHE": os.path.join(cache_root, "modelscope"),
    "MINIMAX_H3_CACHE": os.path.join(cache_root, "minimax-h3"),
}
for k, v in env_map.items():
    os.makedirs(v, exist_ok=True)
    os.environ[k] = v

# Persist env vars into /etc/profile.d and ~/.bashrc so !shell subprocesses inherit them too
profile_lines = [f'export {k}="{v}"' for k, v in env_map.items()]
with open("/tmp/astrorder_drive_env.sh", "w", encoding="utf-8") as fp:
    fp.write("\n".join(profile_lines) + "\n")

def link_cache(link_path, target_path):
    p = pathlib.Path(link_path)
    p.parent.mkdir(parents=True, exist_ok=True)
    if p.is_symlink():
        if os.readlink(str(p)) == target_path:
            return
        p.unlink()
    elif p.exists():
        # Migrate existing empty or temporary dir safely without overwriting Drive cache
        if p.is_dir() and not any(p.iterdir()):
            p.rmdir()
        else:
            backup = str(p) + ".local_bak"
            if not os.path.exists(backup):
                shutil.move(str(p), backup)
            else:
                shutil.rmtree(str(p), ignore_errors=True)
    os.symlink(target_path, str(p))

link_cache("/root/.cache/huggingface", env_map["HF_HOME"])
link_cache("/root/.cache/torch", env_map["TORCH_HOME"])
link_cache("/root/.cache/modelscope", env_map["MODELSCOPE_CACHE"])
link_cache("/content/models", cache_root)

def dir_size_bytes(path_str):
    total = 0
    for root_dir, _, files in os.walk(path_str):
        for fname in files:
            try:
                total += os.path.getsize(os.path.join(root_dir, fname))
            except OSError:
                pass
    return total

models = []
total_bytes = 0
for entry in sorted(os.listdir(cache_root)):
    full = os.path.join(cache_root, entry)
    if not os.path.isdir(full) or entry == "outputs":
        continue
    sz = dir_size_bytes(full)
    total_bytes += sz
    if sz > 0:
        models.append({"name": entry, "path": full, "size_gb": round(sz / (1024**3), 2)})

summary = {
    "mounted": os.path.isdir(os.path.join(mount_root, "MyDrive")),
    "mount_path": mount_root,
    "cache_path": cache_root,
    "total_size_gb": round(total_bytes / (1024**3), 2),
    "cached_models": models,
}
print("__ASTR_DRIVE_SUMMARY__" + json.dumps(summary, ensure_ascii=False))
`, mountRoot, fullCachePath)

	res, err := j.ExecuteCodeWithOptions(ctx, proxyURL, proxyToken, kernelID, code, ExecuteOptions{
		AllowStdin:        true,
		InterruptOnCancel: true,
		OnColabRequest:    onColabRequest,
	})
	if err != nil {
		return nil, err
	}
	if !res.OK {
		return nil, fmt.Errorf("google drive mount failed: %s", strings.TrimSpace(res.ErrorText+"\n"+res.Stderr))
	}

	for _, line := range strings.Split(res.Stdout, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "__ASTR_DRIVE_SUMMARY__") {
			continue
		}
		var summary DriveMountSummary
		if uErr := json.Unmarshal([]byte(strings.TrimPrefix(line, "__ASTR_DRIVE_SUMMARY__")), &summary); uErr == nil {
			summary.KernelID = res.KernelID
			return &summary, nil
		}
	}
	return &DriveMountSummary{
		Mounted:   true,
		MountPath: mountRoot,
		CachePath: fullCachePath,
		KernelID:  res.KernelID,
	}, nil
}

// ProbeGPU executes a fast nvidia-smi query on the remote runtime and parses VRAM & utilization.
func (j *JupyterClient) ProbeGPU(ctx context.Context, proxyURL, proxyToken, kernelID string) (*GPUTelemetry, string, error) {
	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	code := `import subprocess
try:
    out = subprocess.check_output(
        ["nvidia-smi", "--query-gpu=name,memory.used,memory.total,utilization.gpu", "--format=csv,noheader,nounits"],
        text=True, timeout=8
    ).strip().splitlines()
    if out:
        print("__ASTR_GPU__" + out[0])
except Exception as exc:
    print("__ASTR_GPU_ERR__" + str(exc))
`
	res, err := j.ExecuteCode(probeCtx, proxyURL, proxyToken, kernelID, code, nil)
	if err != nil {
		return nil, kernelID, err
	}
	for _, line := range strings.Split(res.Stdout, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "__ASTR_GPU__") {
			continue
		}
		parts := strings.Split(strings.TrimPrefix(line, "__ASTR_GPU__"), ",")
		if len(parts) < 4 {
			continue
		}
		used, _ := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
		total, _ := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
		util, _ := strconv.ParseFloat(strings.TrimSpace(parts[3]), 64)
		pct := 0.0
		if total > 0 {
			pct = (used / total) * 100
		}
		return &GPUTelemetry{
			GPUName:     strings.TrimSpace(parts[0]),
			VRAMUsedMB:  used,
			VRAMTotalMB: total,
			VRAMPercent: pct,
			GPUUtilPct:  util,
			CapturedAt:  time.Now().UTC().Format(time.RFC3339),
		}, res.KernelID, nil
	}
	return nil, res.KernelID, nil
}

// UploadFile uploads bytes to a remote path inside the Colab runtime via Jupyter Contents API.
func (j *JupyterClient) UploadFile(ctx context.Context, proxyURL, proxyToken, remotePath string, content []byte) error {
	clean := strings.TrimLeft(strings.TrimSpace(remotePath), "/")
	if clean == "" {
		return fmt.Errorf("%w: remote_path is required", ErrInvalid)
	}
	u := j.buildRuntimeURL(proxyURL, proxyToken, "/api/contents/"+escapePathSegments(clean), nil)
	payload := map[string]any{
		"name":    path.Base(clean),
		"path":    clean,
		"type":    "file",
		"format":  "base64",
		"content": base64.StdEncoding.EncodeToString(content),
		"chunk":   1,
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, bytes.NewReader(bodyBytes))
	if err != nil {
		return err
	}
	req.Header = j.requestHeaders(proxyToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := j.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("upload remote file %s: %w", clean, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return fmt.Errorf("upload remote file %s HTTP %d: %s", clean, resp.StatusCode, truncateText(string(errBody), 240))
	}
	return nil
}

// DownloadFile retrieves a file from the remote Colab runtime via Jupyter Contents API.
func (j *JupyterClient) DownloadFile(ctx context.Context, proxyURL, proxyToken, remotePath string) ([]byte, error) {
	clean := strings.TrimLeft(strings.TrimSpace(remotePath), "/")
	if clean == "" {
		return nil, fmt.Errorf("%w: remote_path is required", ErrInvalid)
	}
	u := j.buildRuntimeURL(proxyURL, proxyToken, "/api/contents/"+escapePathSegments(clean), url.Values{"content": {"1"}})
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header = j.requestHeaders(proxyToken)

	resp, err := j.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("download remote file %s: %w", clean, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%w: remote file %s", ErrNotFound, clean)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return nil, fmt.Errorf("download remote file %s HTTP %d: %s", clean, resp.StatusCode, truncateText(string(errBody), 240))
	}

	var parsed struct {
		Type    string `json:"type"`
		Format  string `json:"format"`
		Content any    `json:"content"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxArtifactBytes)).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("decode contents response for %s: %w", clean, err)
	}
	if parsed.Type == "directory" {
		return nil, fmt.Errorf("%w: %s is a directory", ErrInvalid, clean)
	}
	switch parsed.Format {
	case "base64":
		b64, _ := parsed.Content.(string)
		b64 = strings.ReplaceAll(b64, "\n", "")
		return base64.StdEncoding.DecodeString(b64)
	case "json":
		return json.MarshalIndent(parsed.Content, "", "  ")
	default:
		if str, ok := parsed.Content.(string); ok {
			return []byte(str), nil
		}
		return json.Marshal(parsed.Content)
	}
}

func toWebSocketURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	}
	return u.String(), nil
}

func escapePathSegments(cleanPath string) string {
	parts := strings.Split(cleanPath, "/")
	for i, seg := range parts {
		parts[i] = url.PathEscape(seg)
	}
	return strings.Join(parts, "/")
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func toStringSlice(raw any) []string {
	arr, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
