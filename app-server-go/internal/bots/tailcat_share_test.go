package bots

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/store"
	"astrorder.dev/app-server/internal/targetfs"
)

type fakeTailcatTunnel struct {
	addr     string
	mcpPort  int
	httpPort int
	done     chan struct{}
	once     sync.Once
}

func (f *fakeTailcatTunnel) Address() string       { return f.addr }
func (f *fakeTailcatTunnel) MCPPort() int          { return f.mcpPort }
func (f *fakeTailcatTunnel) HTTPPort() int         { return f.httpPort }
func (f *fakeTailcatTunnel) Done() <-chan struct{} { return f.done }
func (f *fakeTailcatTunnel) ExitErr() error        { return nil }
func (f *fakeTailcatTunnel) Close() error {
	f.once.Do(func() { close(f.done) })
	return nil
}

func TestBotTailcatShareEndToEndMCPStdioHTTPQuotaAndFileSandbox(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	botWS := filepath.Join(tmp, "video-bot")
	if err := os.MkdirAll(filepath.Join(botWS, ".agents", "skills", "demo-skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(botWS, "AGENTS.md"), []byte("# Video Bot\nDeliver concise results.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(botWS, ".agents", "skills", "demo-skill", "SKILL.md"), []byte("---\nname: demo-skill\ndescription: Demo workflow\n---\n# Demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Secret outside inbox/output that a guest MUST NOT be able to read via bot_read_artifact.
	if err := os.WriteFile(filepath.Join(botWS, "secret.env"), []byte("API_KEY=top-secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	resolver := targetfs.NewResolver(targetfs.ResolverOptions{
		Store:            st,
		DefaultWorkspace: botWS,
		AllowedRoots:     []string{tmp},
		AllowTempDirs:    true,
	})

	var mu sync.Mutex
	var spawnedApprovals []string
	var spawnedPrompts []string
	var sentReplies []string
	historyBySession := map[string][]map[string]any{}

	svc := NewService(Options{
		Store:      st,
		Authorizer: allowBrowserAuth{},
		Resolver:   resolver,
		DataDir:    tmp,
		TailcatStarter: func(_ context.Context, _, _, _ string) (TailcatTunnel, error) {
			return &fakeTailcatTunnel{
				addr:     "tcTestAddr1234567890ABCDEF",
				mcpPort:  7777,
				httpPort: 80,
				done:     make(chan struct{}),
			}, nil
		},
		Spawner: func(_ context.Context, req SpawnRequest) (*SpawnResult, error) {
			sid := "sess-" + randomHex(3)
			mu.Lock()
			spawnedApprovals = append(spawnedApprovals, req.ApprovalMode)
			spawnedPrompts = append(spawnedPrompts, req.Prompt)
			historyBySession[sid] = []map[string]any{
				{"role": "user", "kind": "text", "text": req.Prompt},
				{"role": "assistant", "kind": "text", "text": "Bot 完成回复：已收到任务。"},
			}
			mu.Unlock()
			return &SpawnResult{
				Session: map[string]any{
					"id":       sid,
					"agent_id": req.AgentID,
					"status":   "idle",
				},
			}, nil
		},
		Sender: func(_ context.Context, _, sessionID, text string) error {
			mu.Lock()
			sentReplies = append(sentReplies, text)
			historyBySession[sessionID] = append(historyBySession[sessionID],
				map[string]any{"role": "user", "kind": "text", "text": text},
				map[string]any{"role": "assistant", "kind": "text", "text": "Bot 追问回复：已补充细节。"},
			)
			mu.Unlock()
			return nil
		},
		HistoryReader: func(_ context.Context, _, sessionID string, _ int) ([]map[string]any, error) {
			mu.Lock()
			defer mu.Unlock()
			return append([]map[string]any(nil), historyBySession[sessionID]...), nil
		},
	})
	defer func() { _ = svc.Close(context.Background()) }()

	bot, err := svc.registry.Create(context.Background(), CreateBotRequest{
		Name:                "视频专才 Bot",
		Slug:                "video-bot",
		Description:         "负责短视频脚本与渲染交付",
		Workspace:           botWS,
		DefaultAgentID:      "agent-1",
		DefaultApprovalMode: ApprovalModeFullAccess,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Start share via HTTP management API (security_mode=approval, max_calls=2, allow_files=true).
	startBody := `{"ttl_minutes":60,"max_calls":2,"security_mode":"approval","allow_files":true,"note":"给测试同学联调用"}`
	startW := httptest.NewRecorder()
	svc.ServeHTTP(startW, httptest.NewRequest(http.MethodPost, BasePath+"/"+bot.ID+"/share", strings.NewReader(startBody)))
	if startW.Code != http.StatusOK {
		t.Fatalf("start share status=%d body=%s", startW.Code, startW.Body.String())
	}
	var startResp struct {
		OK    bool         `json:"ok"`
		Share BotShareView `json:"share"`
	}
	if err := json.Unmarshal(startW.Body.Bytes(), &startResp); err != nil {
		t.Fatal(err)
	}
	sh := startResp.Share
	if sh.Address != "tcTestAddr1234567890ABCDEF" || sh.MCPPort != 7777 || sh.HTTPPort != 80 {
		t.Fatalf("unexpected share view: %+v", sh)
	}
	if !strings.Contains(sh.AgentPrompt, "tcTestAddr1234567890ABCDEF") || !strings.Contains(sh.AgentPrompt, "claude mcp add video-bot -- tailcat tcTestAddr1234567890ABCDEF 7777") {
		t.Fatalf("agent prompt missing expected MCP instructions: %s", sh.AgentPrompt)
	}

	// 2. Connect directly to the raw TCP MCP stdio listener (port 7777 target) as an external Agent.
	conn, err := net.DialTimeout("tcp", sh.LocalMCPAddr, 3*time.Second)
	if err != nil {
		t.Fatalf("dial local MCP listener: %v", err)
	}
	defer conn.Close()
	reader := bufio.NewReader(conn)
	rpcCall := func(payload string) mcpRPCResponse {
		t.Helper()
		if _, err := conn.Write([]byte(payload + "\n")); err != nil {
			t.Fatal(err)
		}
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		var resp mcpRPCResponse
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatalf("unmarshal mcp response %q: %v", line, err)
		}
		return resp
	}

	initResp := rpcCall(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	if initResp.Error != nil {
		t.Fatalf("initialize error: %+v", initResp.Error)
	}
	toolsResp := rpcCall(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if toolsResp.Error != nil {
		t.Fatalf("tools/list error: %+v", toolsResp.Error)
	}
	toolsRaw, _ := json.Marshal(toolsResp.Result)
	for _, wantTool := range []string{"bot_info", "bot_ask", "bot_job_status", "bot_reply", "bot_upload_file", "bot_list_artifacts", "bot_read_artifact"} {
		if !strings.Contains(string(toolsRaw), wantTool) {
			t.Fatalf("tools/list missing %q: %s", wantTool, string(toolsRaw))
		}
	}

	// Upload a file into isolated share inbox via MCP tool.
	uploadResp := rpcCall(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"bot_upload_file","arguments":{"filename":"brief.md","content":"# Brief\nMake a 30s video"}}}`)
	uploadRaw, _ := json.Marshal(uploadResp.Result)
	if !strings.Contains(string(uploadRaw), "brief.md") {
		t.Fatalf("upload failed: %s", string(uploadRaw))
	}

	// Security check: reading a file outside share inbox/output MUST fail!
	escapeResp := rpcCall(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"bot_read_artifact","arguments":{"path":"secret.env"}}}`)
	escapeRaw, _ := json.Marshal(escapeResp.Result)
	if !strings.Contains(string(escapeRaw), `"isError":true`) || strings.Contains(string(escapeRaw), "top-secret") {
		t.Fatalf("secret.env should be blocked, got: %s", string(escapeRaw))
	}

	// Call #1: bot_ask over MCP stdio (attaching uploaded file, synchronous wait).
	askResp := rpcCall(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"bot_ask","arguments":{"prompt":"帮我写个30秒脚本","attach_files":["brief.md"],"wait":true,"timeout_seconds":5}}}`)
	askMap, _ := askResp.Result.(map[string]any)
	askContent := askMap["content"].([]any)[0].(map[string]any)["text"].(string)
	var jobOut shareJobResult
	if err := json.Unmarshal([]byte(askContent), &jobOut); err != nil {
		t.Fatalf("parse bot_ask output %q: %v", askContent, err)
	}
	if jobOut.Status != "completed" || !strings.Contains(jobOut.Reply, "Bot 完成回复") || jobOut.JobID == "" {
		t.Fatalf("unexpected bot_ask result: %+v", jobOut)
	}
	mu.Lock()
	if len(spawnedApprovals) != 1 || spawnedApprovals[0] != ApprovalModeManual {
		t.Fatalf("expected approval_mode=manual for security_mode=approval, got %v", spawnedApprovals)
	}
	if !strings.Contains(spawnedPrompts[0], "受控访客模式") {
		t.Fatalf("expected guest security guardrail in prompt, got %s", spawnedPrompts[0])
	}
	mu.Unlock()

	// 3. Verify virtual Port 80 HTTP server: /SKILL.md, /api/info, /api/jobs/:id/reply (Call #2), and quota enforcement (Call #3 rejected!).
	httpBase := "http://" + sh.LocalHTTPAddr
	skillRes, err := http.Get(httpBase + "/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	skillBody, _ := io.ReadAll(skillRes.Body)
	skillRes.Body.Close()
	if skillRes.StatusCode != 200 || !strings.Contains(string(skillBody), "/api/ask") {
		t.Fatalf("SKILL.md status=%d body=%s", skillRes.StatusCode, string(skillBody))
	}

	// Call #2: follow-up reply over HTTP REST.
	replyRes, err := http.Post(httpBase+"/api/jobs/"+jobOut.JobID+"/reply", "application/json", strings.NewReader(`{"text":"再精简成15秒","wait":true,"timeout_seconds":5}`))
	if err != nil {
		t.Fatal(err)
	}
	var replyOut shareJobResult
	_ = json.NewDecoder(replyRes.Body).Decode(&replyOut)
	replyRes.Body.Close()
	if replyRes.StatusCode != 200 || replyOut.Status != "completed" || !strings.Contains(replyOut.Reply, "Bot 追问回复") {
		t.Fatalf("reply status=%d out=%+v", replyRes.StatusCode, replyOut)
	}

	// Call #3: exceeds max_calls=2 -> MUST be rejected!
	overRes, err := http.Post(httpBase+"/api/ask", "application/json", strings.NewReader(`{"prompt":"第三次提问"}`))
	if err != nil {
		t.Fatal(err)
	}
	overBody, _ := io.ReadAll(overRes.Body)
	overRes.Body.Close()
	if overRes.StatusCode == 200 || !strings.Contains(string(overBody), "调用上限") {
		t.Fatalf("expected quota limit rejection, got status=%d body=%s", overRes.StatusCode, string(overBody))
	}

	// 4. BotSummary list includes active_share brief.
	listW := httptest.NewRecorder()
	svc.ServeHTTP(listW, httptest.NewRequest(http.MethodGet, BasePath, nil))
	if listW.Code != 200 || !strings.Contains(listW.Body.String(), "tcTestAddr1234567890ABCDEF") {
		t.Fatalf("GET /api/v1/bots missing active_share: %d %s", listW.Code, listW.Body.String())
	}

	// 5. Stop share cleanly tears down listeners & tunnel.
	stopW := httptest.NewRecorder()
	svc.ServeHTTP(stopW, httptest.NewRequest(http.MethodDelete, BasePath+"/"+bot.ID+"/share", nil))
	if stopW.Code != 200 || !strings.Contains(stopW.Body.String(), `"stopped":true`) {
		t.Fatalf("DELETE share failed: %d %s", stopW.Code, stopW.Body.String())
	}
	if _, dialErr := net.DialTimeout("tcp", sh.LocalMCPAddr, 300*time.Millisecond); dialErr == nil {
		t.Fatalf("expected MCP loopback listener to be closed after StopShare")
	}
}

func TestBotTailcatMultiplePeerToPeerSharesIsolationAndIndividualRevoke(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	botWS := filepath.Join(tmp, "shared-bot")
	if err := os.MkdirAll(botWS, 0o755); err != nil {
		t.Fatal(err)
	}

	resolver := targetfs.NewResolver(targetfs.ResolverOptions{
		Store:            st,
		DefaultWorkspace: botWS,
		AllowedRoots:     []string{tmp},
		AllowTempDirs:    true,
	})

	var mu sync.Mutex
	addrSeq := 0
	addrs := []string{"tcPeerAlice0000000000000001", "tcPeerBob000000000000000002"}
	var spawnedTitles []string
	historyBySession := map[string][]map[string]any{}

	svc := NewService(Options{
		Store:      st,
		Authorizer: allowBrowserAuth{},
		Resolver:   resolver,
		DataDir:    tmp,
		TailcatStarter: func(_ context.Context, _, _, _ string) (TailcatTunnel, error) {
			mu.Lock()
			addr := addrs[addrSeq%len(addrs)]
			addrSeq++
			mu.Unlock()
			return &fakeTailcatTunnel{
				addr:     addr,
				mcpPort:  7777,
				httpPort: 80,
				done:     make(chan struct{}),
			}, nil
		},
		Spawner: func(_ context.Context, req SpawnRequest) (*SpawnResult, error) {
			sid := "sess-" + randomHex(3)
			mu.Lock()
			spawnedTitles = append(spawnedTitles, req.Title)
			historyBySession[sid] = []map[string]any{
				{"role": "assistant", "kind": "text", "text": "回复给：" + req.Title},
			}
			mu.Unlock()
			return &SpawnResult{
				Session: map[string]any{
					"id":       sid,
					"agent_id": req.AgentID,
					"status":   "idle",
				},
			}, nil
		},
		HistoryReader: func(_ context.Context, _, sessionID string, _ int) ([]map[string]any, error) {
			mu.Lock()
			defer mu.Unlock()
			return append([]map[string]any(nil), historyBySession[sessionID]...), nil
		},
	})
	defer func() { _ = svc.Close(context.Background()) }()

	bot, err := svc.registry.Create(context.Background(), CreateBotRequest{
		Name:           "架构助手",
		Slug:           "arch-bot",
		Workspace:      botWS,
		DefaultAgentID: "agent-1",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Create two concurrent P2P shares on the SAME Bot for two different recipients.
	startOne := func(body string) BotShareView {
		t.Helper()
		w := httptest.NewRecorder()
		svc.ServeHTTP(w, httptest.NewRequest(http.MethodPost, BasePath+"/"+bot.ID+"/shares", strings.NewReader(body)))
		if w.Code != http.StatusOK {
			t.Fatalf("POST shares status=%d body=%s", w.Code, w.Body.String())
		}
		var resp struct {
			OK    bool         `json:"ok"`
			Share BotShareView `json:"share"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		return resp.Share
	}

	alice := startOne(`{"recipient":"张三","security_mode":"read_only","max_calls":5,"allow_files":true}`)
	bob := startOne(`{"recipient":"李四","security_mode":"approval","max_calls":10,"allow_files":true}`)

	if alice.ID == bob.ID || alice.Address == bob.Address {
		t.Fatalf("expected distinct P2P channels, got alice=%+v bob=%+v", alice, bob)
	}
	if alice.Recipient != "张三" || bob.Recipient != "李四" {
		t.Fatalf("unexpected recipients: alice=%q bob=%q", alice.Recipient, bob.Recipient)
	}
	if !strings.Contains(alice.AgentPrompt, "张三") || !strings.Contains(bob.AgentPrompt, "李四") {
		t.Fatalf("expected recipient name inside each exclusive prompt")
	}

	// GET /api/v1/bots/{id}/shares must list BOTH concurrent shares.
	listSharesW := httptest.NewRecorder()
	svc.ServeHTTP(listSharesW, httptest.NewRequest(http.MethodGet, BasePath+"/"+bot.ID+"/shares", nil))
	if listSharesW.Code != http.StatusOK {
		t.Fatalf("GET bot shares status=%d body=%s", listSharesW.Code, listSharesW.Body.String())
	}
	var listSharesResp struct {
		Shares []BotShareView `json:"shares"`
	}
	if err := json.Unmarshal(listSharesW.Body.Bytes(), &listSharesResp); err != nil {
		t.Fatal(err)
	}
	if len(listSharesResp.Shares) != 2 {
		t.Fatalf("expected 2 concurrent P2P shares, got %d", len(listSharesResp.Shares))
	}

	// GET /api/v1/bots summary must expose active_share_count=2 and both briefs.
	summaryW := httptest.NewRecorder()
	svc.ServeHTTP(summaryW, httptest.NewRequest(http.MethodGet, BasePath, nil))
	if !strings.Contains(summaryW.Body.String(), `"active_share_count":2`) ||
		!strings.Contains(summaryW.Body.String(), "张三") ||
		!strings.Contains(summaryW.Body.String(), "李四") {
		t.Fatalf("expected BotSummary to include both P2P shares, got: %s", summaryW.Body.String())
	}

	// 2. Verify strict cross-recipient isolation: Alice uploads a file and creates a job; Bob MUST NOT read Alice's file or job.
	aliceHTTP := "http://" + alice.LocalHTTPAddr
	bobHTTP := "http://" + bob.LocalHTTPAddr

	upRes, err := http.Post(aliceHTTP+"/api/files/upload", "application/json", strings.NewReader(`{"filename":"alice-doc.txt","content":"alice-private-data"}`))
	if err != nil {
		t.Fatal(err)
	}
	upRes.Body.Close()
	if upRes.StatusCode != http.StatusOK {
		t.Fatalf("alice upload failed: %d", upRes.StatusCode)
	}

	askAliceRes, err := http.Post(aliceHTTP+"/api/ask", "application/json", strings.NewReader(`{"prompt":"帮张三分析","wait":true,"timeout_seconds":5}`))
	if err != nil {
		t.Fatal(err)
	}
	var aliceJob shareJobResult
	_ = json.NewDecoder(askAliceRes.Body).Decode(&aliceJob)
	askAliceRes.Body.Close()
	if askAliceRes.StatusCode != http.StatusOK || aliceJob.JobID == "" {
		t.Fatalf("alice ask failed: status=%d job=%+v", askAliceRes.StatusCode, aliceJob)
	}

	// Bob tries to read Alice's job -> must be 404 Not Found.
	bobReadJobRes, err := http.Get(bobHTTP + "/api/jobs/" + aliceJob.JobID)
	if err != nil {
		t.Fatal(err)
	}
	bobReadJobRes.Body.Close()
	if bobReadJobRes.StatusCode != http.StatusNotFound {
		t.Fatalf("bob MUST NOT access alice's job, got status=%d", bobReadJobRes.StatusCode)
	}

	// Bob tries to read Alice's uploaded file -> must be rejected.
	bobReadFileRes, err := http.Get(bobHTTP + "/api/files/read?path=inbox/" + alice.ID + "/alice-doc.txt")
	if err != nil {
		t.Fatal(err)
	}
	bobFileBody, _ := io.ReadAll(bobReadFileRes.Body)
	bobReadFileRes.Body.Close()
	if bobReadFileRes.StatusCode == http.StatusOK || strings.Contains(string(bobFileBody), "alice-private-data") {
		t.Fatalf("bob MUST NOT read alice's inbox file, got status=%d body=%s", bobReadFileRes.StatusCode, string(bobFileBody))
	}

	// Bob runs his own independent ask -> succeeds and tags 李四 in session title.
	askBobRes, err := http.Post(bobHTTP+"/api/ask", "application/json", strings.NewReader(`{"prompt":"帮李四评审","wait":true,"timeout_seconds":5}`))
	if err != nil {
		t.Fatal(err)
	}
	askBobRes.Body.Close()
	if askBobRes.StatusCode != http.StatusOK {
		t.Fatalf("bob ask failed: %d", askBobRes.StatusCode)
	}
	mu.Lock()
	joinedTitles := strings.Join(spawnedTitles, " | ")
	mu.Unlock()
	if !strings.Contains(joinedTitles, "张三") || !strings.Contains(joinedTitles, "李四") {
		t.Fatalf("expected recipient tags in spawned titles, got: %s", joinedTitles)
	}

	// 3. Revoke ONLY Alice's share -> Alice dies, Bob stays online!
	delAliceW := httptest.NewRecorder()
	svc.ServeHTTP(delAliceW, httptest.NewRequest(http.MethodDelete, BasePath+"/"+bot.ID+"/shares/"+alice.ID, nil))
	if delAliceW.Code != http.StatusOK || !strings.Contains(delAliceW.Body.String(), `"stopped":true`) {
		t.Fatalf("DELETE alice share failed: %d %s", delAliceW.Code, delAliceW.Body.String())
	}
	if _, dialErr := net.DialTimeout("tcp", alice.LocalMCPAddr, 300*time.Millisecond); dialErr == nil {
		t.Fatalf("expected alice MCP listener closed after revoking alice")
	}

	// Bob's channel MUST still be alive!
	bobInfoRes, err := http.Get(bobHTTP + "/api/info")
	if err != nil {
		t.Fatalf("bob should stay online after revoking alice: %v", err)
	}
	bobInfoBody, _ := io.ReadAll(bobInfoRes.Body)
	bobInfoRes.Body.Close()
	if bobInfoRes.StatusCode != http.StatusOK || !strings.Contains(string(bobInfoBody), "李四") {
		t.Fatalf("expected bob /api/info 200 with 李四, got %d %s", bobInfoRes.StatusCode, string(bobInfoBody))
	}

	// 4. Stop all remaining shares for the Bot.
	delAllW := httptest.NewRecorder()
	svc.ServeHTTP(delAllW, httptest.NewRequest(http.MethodDelete, BasePath+"/"+bot.ID+"/shares", nil))
	if delAllW.Code != http.StatusOK || !strings.Contains(delAllW.Body.String(), `"stopped_count":1`) {
		t.Fatalf("DELETE all shares failed: %d %s", delAllW.Code, delAllW.Body.String())
	}
	if _, dialErr := net.DialTimeout("tcp", bob.LocalMCPAddr, 300*time.Millisecond); dialErr == nil {
		t.Fatalf("expected bob MCP listener closed after stopping all shares")
	}
}

func TestExtractTailcatBinaryFromZip(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	fw, err := zw.Create("tailcat_0.6.0_windows_amd64/tailcat.exe")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write([]byte("MZ-fake-tailcat"))
	_ = zw.Close()

	got, err := extractTailcatBinary("tailcat_0.6.0_windows_amd64.zip", buf.Bytes(), "tailcat.exe")
	if err != nil || string(got) != "MZ-fake-tailcat" {
		t.Fatalf("extractTailcatBinary zip = %q err=%v", string(got), err)
	}
}
