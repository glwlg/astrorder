package bastionssh

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf16"

	"golang.org/x/crypto/ssh"
)

func TestParsePuttyArgsFormatsAndRedaction(t *testing.T) {
	// 1. Standard bastion SSO style: -ssh user@host -P 2222 -pw <ephemeral_token> -title <asset>
	cfg, err := ParsePuttyArgs([]string{
		"-ssh", "sso_u1@10.10.10.70", "-P", "2222", "-pw", "one_time_secret_99", "-title", "10.10.10.70-master",
	}, nil)
	if err != nil {
		t.Fatalf("ParsePuttyArgs standard: %v", err)
	}
	if cfg.Host != "10.10.10.70" || cfg.Port != 2222 || cfg.Username != "sso_u1" || cfg.Password != "one_time_secret_99" || cfg.Title != "10.10.10.70-master" {
		t.Fatalf("unexpected parsed config: %+v", cfg)
	}
	if strings.Contains(strings.Join(cfg.SanitizedArgs, " "), "one_time_secret_99") {
		t.Fatalf("secret leaked in SanitizedArgs: %v", cfg.SanitizedArgs)
	}

	// 2. -load saved PuTTY session + -pwfile
	pwFile := filepath.Join(t.TempDir(), "pw.txt")
	if err := os.WriteFile(pwFile, []byte("file_secret_77\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg2, err := ParsePuttyArgs([]string{"-load", "ProdGateway", "-pwfile", pwFile}, func(name string) (*PuttySavedSession, error) {
		if name != "ProdGateway" {
			t.Fatalf("unexpected load session name: %q", name)
		}
		return &PuttySavedSession{
			HostName:   "bastion.corp.local",
			PortNumber: 22022,
			UserName:   "ops_token",
			WinTitle:   "核心网关01",
			Protocol:   "ssh",
		}, nil
	})
	if err != nil {
		t.Fatalf("ParsePuttyArgs -load: %v", err)
	}
	if cfg2.Host != "bastion.corp.local" || cfg2.Port != 22022 || cfg2.Username != "ops_token" || cfg2.Password != "file_secret_77" || cfg2.Title != "核心网关01" {
		t.Fatalf("unexpected -load config: %+v", cfg2)
	}
	if strings.Contains(strings.Join(cfg2.SanitizedArgs, " "), "file_secret_77") {
		t.Fatalf("pwfile secret leaked in SanitizedArgs: %v", cfg2.SanitizedArgs)
	}

	// 3. ssh:// URI with embedded password redaction
	cfg3, err := ParsePuttyArgs([]string{"ssh://alice:uri_secret_88@192.168.1.10:2200"}, nil)
	if err != nil {
		t.Fatalf("ParsePuttyArgs ssh uri: %v", err)
	}
	if cfg3.Host != "192.168.1.10" || cfg3.Port != 2200 || cfg3.Username != "alice" || cfg3.Password != "uri_secret_88" {
		t.Fatalf("unexpected ssh uri config: %+v", cfg3)
	}
	if strings.Contains(strings.Join(cfg3.SanitizedArgs, " "), "uri_secret_88") {
		t.Fatalf("uri secret leaked in SanitizedArgs: %v", cfg3.SanitizedArgs)
	}
}

func TestClassifyCommandConservativeSafety(t *testing.T) {
	cases := []struct {
		cmd  string
		want string
	}{
		{"df -h", RiskReadOnly},
		{"du -xh --max-depth=2 / | sort -hr | head -n 20", RiskReadOnly},
		{"kubectl get pods -A | grep -i crash", RiskReadOnly},
		{"systemctl status docker", RiskReadOnly},
		{"journalctl -u kubelet -n 100 --no-pager", RiskReadOnly},
		{"rm -rf /tmp/foo", RiskDangerous},
		{"kubectl delete pod web-0", RiskDangerous},
		{"systemctl restart nginx", RiskDangerous},
		{"sed -i 's/a/b/g' /etc/hosts", RiskDangerous},
		{"df -h > /tmp/out.txt", RiskWrite},
		{"sudo df -h", RiskWrite},
		{"df -h && ls", RiskWrite},
		{"echo $(whoami)", RiskWrite},
		{"awk '{system(\"id\")}' /etc/passwd", RiskWrite},
	}
	for _, tc := range cases {
		got, _ := ClassifyCommand(tc.cmd)
		if got != tc.want {
			t.Errorf("ClassifyCommand(%q) = %q, want %q", tc.cmd, got, tc.want)
		}
	}
}

// startMockBastionSSH starts a real in-process SSH server simulating a company bastion PTY shell
// (with password auth, PTY input echo, ANSI prompt, and execution of sentinel-wrapped commands).
func startMockBastionSSH(t *testing.T, expectedUser, expectedPass string) (host string, port int, closeFn func()) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}

	serverCfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if c.User() == expectedUser && string(pass) == expectedPass {
				return &ssh.Permissions{}, nil
			}
			return nil, fmt.Errorf("invalid bastion token")
		},
	}
	serverCfg.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go handleMockSSHConn(conn, serverCfg)
		}
	}()

	tcpAddr := ln.Addr().(*net.TCPAddr)
	return "127.0.0.1", tcpAddr.Port, func() { _ = ln.Close() }
}

func handleMockSSHConn(raw net.Conn, cfg *ssh.ServerConfig) {
	defer raw.Close()
	sconn, chans, reqs, err := ssh.NewServerConn(raw, cfg)
	if err != nil {
		return
	}
	defer sconn.Close()
	go ssh.DiscardRequests(reqs)

	for newCh := range chans {
		if newCh.ChannelType() != "session" {
			_ = newCh.Reject(ssh.UnknownChannelType, "unsupported")
			continue
		}
		ch, requests, err := newCh.Accept()
		if err != nil {
			continue
		}
		go func(channel ssh.Channel, in <-chan *ssh.Request) {
			defer channel.Close()
			for req := range in {
				switch req.Type {
				case "pty-req", "window-change":
					_ = req.Reply(true, nil)
				case "shell":
					_ = req.Reply(true, nil)
					_, _ = channel.Write([]byte("\x1b[32mWelcome to Corp Bastion\x1b[0m\r\n[root@master126 ~]# "))
					go serveMockShell(channel)
				default:
					_ = req.Reply(false, nil)
				}
			}
		}(ch, requests)
	}
}

func serveMockShell(ch ssh.Channel) {
	scanner := bufio.NewScanner(ch)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		// Simulate PTY echo of exact raw incoming command (no printf wrapper!).
		_, _ = ch.Write([]byte(line + "\r\n"))

		switch {
		case strings.Contains(line, "fail_cmd"):
			_, _ = ch.Write([]byte("bash: fail_cmd: command not found\r\n[root@master126 ~]# "))
		case strings.HasPrefix(line, "cd "):
			_, _ = ch.Write([]byte("[root@master126 tmp]# "))
		default:
			out := "\x1b[36mFilesystem Size Used Avail Use%\x1b[0m\r\n/dev/vda1  200G 184G 16G   93% /"
			_, _ = ch.Write([]byte(out + "\r\n[root@master126 ~]# "))
		}
	}
}

func TestEndToEndMockSSHPtyHandoffExecApprovalAndZeroSecrets(t *testing.T) {
	host, port, stopSSH := startMockBastionSSH(t, "sso_ops", "ephemeral_pass_123")
	defer stopSSH()

	var enabled atomic.Bool
	enabled.Store(true)

	svc := NewService(Options{
		DataDir:       t.TempDir(),
		ServerURL:     "http://127.0.0.1:30001",
		BridgeExePath: `P:\DevApp\Astrorder\server\plugins\official\bastion-ssh\bin\putty.exe`,
		IsEnabled:     func(context.Context) bool { return enabled.Load() },
	})
	defer svc.Close()

	// 1. Handoff rejects invalid bridge token and non-loopback remote addr.
	badReq := httptest.NewRequest(http.MethodPost, HandoffPath, strings.NewReader(`{}`))
	badReq.RemoteAddr = "127.0.0.1:54321"
	badReq.Header.Set("X-Bastion-Bridge-Token", "wrong")
	badRec := httptest.NewRecorder()
	svc.ServeHandoff(badRec, badReq)
	if badRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong bridge token, got %d", badRec.Code)
	}

	remoteReq := httptest.NewRequest(http.MethodPost, HandoffPath, strings.NewReader(`{}`))
	remoteReq.RemoteAddr = "10.0.0.99:54321"
	remoteReq.Header.Set("X-Bastion-Bridge-Token", svc.BridgeToken())
	remoteRec := httptest.NewRecorder()
	svc.ServeHandoff(remoteRec, remoteReq)
	if remoteRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback handoff, got %d", remoteRec.Code)
	}

	// 2. Valid handoff connects to mock SSH bastion and exposes zero password in status/diagnostics.
	payload, _ := json.Marshal(DialConfig{
		Host:          host,
		Port:          port,
		Username:      "sso_ops",
		Password:      "ephemeral_pass_123",
		Title:         "master126",
		SanitizedArgs: []string{"-ssh", "sso_ops@127.0.0.1", "-P", fmt.Sprintf("%d", port), "-pw", "***"},
	})
	okReq := httptest.NewRequest(http.MethodPost, HandoffPath, bytes.NewReader(payload))
	okReq.RemoteAddr = "127.0.0.1:54321"
	okReq.Header.Set("X-Bastion-Bridge-Token", svc.BridgeToken())
	okRec := httptest.NewRecorder()
	svc.ServeHandoff(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("handoff failed: code=%d body=%s", okRec.Code, okRec.Body.String())
	}

	var handoffResp struct {
		OK      bool           `json:"ok"`
		Session SessionSummary `json:"session"`
	}
	if err := json.Unmarshal(okRec.Body.Bytes(), &handoffResp); err != nil || !handoffResp.OK || handoffResp.Session.ID == "" {
		t.Fatalf("unexpected handoff response: %s", okRec.Body.String())
	}
	snapBytes, _ := json.Marshal(svc.StatusSnapshot())
	if strings.Contains(string(snapBytes), "ephemeral_pass_123") {
		t.Fatalf("ephemeral password leaked in StatusSnapshot: %s", string(snapBytes))
	}

	// 3. ExecuteForUser runs pure unwrapped command through live PTY, strips ANSI and PTY echo.
	// Wait briefly for the initial welcome prompt to land in ring buffer.
	time.Sleep(100 * time.Millisecond)
	res, err := svc.ExecuteForUser(context.Background(), handoffResp.Session.ID, ExecRequest{Command: "df -h"})
	if err != nil {
		t.Fatalf("ExecuteForUser df -h: %v", err)
	}
	if !res.OK || !strings.Contains(res.Output, "/dev/vda1") {
		t.Fatalf("unexpected exec result: %+v", res)
	}
	if strings.Contains(res.Output, "printf") || strings.Contains(res.Output, "__ASTR_S_") || strings.Contains(res.Output, "\x1b[") {
		t.Fatalf("expected clean output without printf/sentinel/ANSI, got %q", res.Output)
	}

	// Command with directory prompt change (cd /tmp -> [root@master126 tmp]#) completes cleanly with empty output.
	cdRes, err := svc.ExecuteForUser(context.Background(), handoffResp.Session.ID, ExecRequest{Command: "cd /tmp"})
	if err != nil || !cdRes.OK || cdRes.Output != "" {
		t.Fatalf("expected clean cd /tmp completion, got res=%+v err=%v", cdRes, err)
	}

	// 4. Agent exec in manual mode requires explicit human approval.
	agentDone := make(chan *ExecResult, 1)
	agentErr := make(chan error, 1)
	go func() {
		r, e := svc.ExecuteForAgent(context.Background(), handoffResp.Session.ID, "df -h", "antigravity", 15)
		if e != nil {
			agentErr <- e
			return
		}
		agentDone <- r
	}()

	var pending []ApprovalItem
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		pending = svc.ListPendingApprovals()
		if len(pending) == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(pending) != 1 || pending[0].Command != "df -h" {
		t.Fatalf("expected 1 pending approval in manual mode, got %+v", pending)
	}
	if _, err := svc.DecideApproval(pending[0].ID, true); err != nil {
		t.Fatalf("DecideApproval: %v", err)
	}
	select {
	case r := <-agentDone:
		if !r.OK || !strings.Contains(r.Output, "/dev/vda1") {
			t.Fatalf("unexpected approved agent result: %+v", r)
		}
	case e := <-agentErr:
		t.Fatalf("approved agent exec failed: %v", e)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for approved agent exec")
	}

	// 5. readonly_auto mode executes verified readonly df -h immediately, but still blocks dangerous rm!
	if _, err := svc.UpdateConfig(context.Background(), Config{Policy: PolicyReadOnlyAuto}); err != nil {
		t.Fatal(err)
	}
	autoRes, err := svc.ExecuteForAgent(context.Background(), handoffResp.Session.ID, "df -h", "antigravity", 15)
	if err != nil || !autoRes.OK {
		t.Fatalf("expected readonly_auto to run df -h without approval: res=%+v err=%v", autoRes, err)
	}

	rejectErr := make(chan error, 1)
	go func() {
		_, e := svc.ExecuteForAgent(context.Background(), handoffResp.Session.ID, "rm -rf /tmp/test", "antigravity", 15)
		rejectErr <- e
	}()
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		pending = svc.ListPendingApprovals()
		if len(pending) == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(pending) != 1 || pending[0].Risk != RiskDangerous {
		t.Fatalf("expected dangerous command to require approval even in readonly_auto, got %+v", pending)
	}
	if _, err := svc.DecideApproval(pending[0].ID, false); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-rejectErr:
		if e == nil || !strings.Contains(e.Error(), "拒绝") {
			t.Fatalf("expected rejection error, got %v", e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for rejected dangerous command")
	}

	// 6. Disabling plugin immediately blocks handoff.
	enabled.Store(false)
	disReq := httptest.NewRequest(http.MethodPost, HandoffPath, io.NopCloser(strings.NewReader(`{}`)))
	disReq.RemoteAddr = "127.0.0.1:54321"
	disReq.Header.Set("X-Bastion-Bridge-Token", svc.BridgeToken())
	disRec := httptest.NewRecorder()
	svc.ServeHandoff(disRec, disReq)
	if disRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when plugin disabled, got %d", disRec.Code)
	}
}

func TestOfficialXshellClientRelayLifecycleLogTailAndFallback(t *testing.T) {
	dataDir := t.TempDir()
	svc := NewService(Options{
		DataDir:              dataDir,
		ServerURL:            "http://127.0.0.1:30001",
		XshellScriptPath:     `P:\DevApp\Astrorder\server\plugins\official\bastion-ssh\scripts\astrorder-xshell-bridge.js`,
		SecureCRTScriptPath:  `P:\DevApp\Astrorder\server\plugins\official\bastion-ssh\scripts\astrorder-securecrt-bridge.py`,
		RelayHeartbeatWindow: 1500 * time.Millisecond,
	})
	defer svc.Close()

	// 1. Register via text format with initial screen snapshot (just like astrorder-xshell-bridge.js).
	regReq := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/bastion-ssh/client/register?format=text&client=xshell&title=10.10.10.70-master126",
		strings.NewReader("[root@master126 ~]# uptime\r\n 12:00:00 up 30 days\r\n"),
	)
	regReq.RemoteAddr = "127.0.0.1:55111"
	regReq.Header.Set("X-Bastion-Bridge-Token", svc.BridgeToken())
	regRec := httptest.NewRecorder()
	svc.ServeBridge(regRec, regReq)
	if regRec.Code != http.StatusOK {
		t.Fatalf("client register failed: code=%d body=%s", regRec.Code, regRec.Body.String())
	}

	var sessionID, logPath string
	for _, line := range strings.Split(regRec.Body.String(), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			switch k {
			case "SESSION_ID":
				sessionID = v
			case "LOG_PATH":
				logPath = v
			}
		}
	}
	if sessionID == "" || logPath == "" {
		t.Fatalf("missing SESSION_ID or LOG_PATH in response: %q", regRec.Body.String())
	}
	if !strings.HasPrefix(logPath, filepath.Join(dataDir, "bastion-ssh", "logs")) {
		t.Fatalf("expected server-controlled log path under dataDir/bastion-ssh/logs, got %q", logPath)
	}

	// Verify session summary inferred host IP, client_type, and initial screen replay.
	sessions := svc.ListSessions()
	if len(sessions) != 1 || sessions[0].ID != sessionID || sessions[0].Host != "10.10.10.70" || sessions[0].ClientType != ClientXshell {
		t.Fatalf("unexpected registered xshell session: %+v", sessions)
	}
	if !strings.Contains(sessions[0].TailPreview, "up 30 days") {
		t.Fatalf("expected initial screen in TailPreview, got %q", sessions[0].TailPreview)
	}

	// 2. Idle poll returns 204 immediately (non-blocking) and supports dynamic title update.
	pollIdleReq := httptest.NewRequest(
		http.MethodGet,
		fmt.Sprintf("/api/v1/bastion-ssh/client/%s/poll?format=text&title=10.10.10.71-worker02", sessionID),
		nil,
	)
	pollIdleReq.RemoteAddr = "127.0.0.1:55111"
	pollIdleReq.Header.Set("X-Bastion-Bridge-Token", svc.BridgeToken())
	pollIdleRec := httptest.NewRecorder()
	svc.ServeBridge(pollIdleRec, pollIdleReq)
	if pollIdleRec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 No Content on idle poll, got %d body=%q", pollIdleRec.Code, pollIdleRec.Body.String())
	}
	if got := svc.getSession(sessionID).GetTitle(); got != "10.10.10.71-worker02" {
		t.Fatalf("expected dynamically updated title, got %q", got)
	}

	// 3. ExecuteForUser queues pure raw command (zero printf wrapper!) -> Xshell polls it -> writes UTF-8 output to logPath -> reports live prompt.
	prompt := "[root@master126 ~]# "
	pollPromptReq := httptest.NewRequest(
		http.MethodGet,
		fmt.Sprintf("/api/v1/bastion-ssh/client/%s/poll?format=text&line=%s", sessionID, url.QueryEscape(prompt)),
		nil,
	)
	pollPromptReq.RemoteAddr = "127.0.0.1:55111"
	pollPromptReq.Header.Set("X-Bastion-Bridge-Token", svc.BridgeToken())
	svc.ServeBridge(httptest.NewRecorder(), pollPromptReq)

	execDone := make(chan *ExecResult, 1)
	execErr := make(chan error, 1)
	go func() {
		res, err := svc.ExecuteForUser(context.Background(), sessionID, ExecRequest{Command: "df -h", TimeoutSec: 5})
		if err != nil {
			execErr <- err
			return
		}
		execDone <- res
	}()

	var cmdPayload string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		pReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/bastion-ssh/client/%s/poll?format=text&line=%s", sessionID, url.QueryEscape(prompt)), nil)
		pReq.RemoteAddr = "127.0.0.1:55111"
		pReq.Header.Set("X-Bastion-Bridge-Token", svc.BridgeToken())
		pRec := httptest.NewRecorder()
		svc.ServeBridge(pRec, pReq)
		if pRec.Code == http.StatusOK && pRec.Body.Len() > 0 {
			cmdPayload = pRec.Body.String()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if strings.TrimSpace(cmdPayload) != "df -h" {
		t.Fatalf("expected pure unwrapped 'df -h' payload (zero printf), got %q", cmdPayload)
	}

	// Simulate official Xshell writing UTF-8 BOM + echoed command + colored output into logPath,
	// then returning to live prompt on subsequent poll.
	logContent := "\xef\xbb\xbf[root@master126 ~]# df -h\n\x1b[32m/dev/mapper/openeuler-root 208G 184G 15G 93% /\x1b[0m\n"
	if err := os.WriteFile(logPath, []byte(logContent), 0o600); err != nil {
		t.Fatalf("write mock xshell log file: %v", err)
	}
	// Let tailLogFile ingest logContent, then report live prompt back via /poll.
	time.Sleep(100 * time.Millisecond)
	pAfter := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/bastion-ssh/client/%s/poll?format=text&line=%s", sessionID, url.QueryEscape(prompt)), nil)
	pAfter.RemoteAddr = "127.0.0.1:55111"
	pAfter.Header.Set("X-Bastion-Bridge-Token", svc.BridgeToken())
	svc.ServeBridge(httptest.NewRecorder(), pAfter)

	select {
	case res := <-execDone:
		if !res.OK || !strings.Contains(res.Output, "/dev/mapper/openeuler-root") {
			t.Fatalf("unexpected xshell log-tailed exec result: %+v", res)
		}
		if strings.Contains(res.Output, "\x1b[") || strings.Contains(res.Output, "df -h") {
			t.Fatalf("expected clean ANSI/echo-stripped output, got %q", res.Output)
		}
	case err := <-execErr:
		t.Fatalf("ExecuteForUser on xshell relay failed: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for log-tailed xshell exec result")
	}

	// 4. Direct POST /output fallback (screen-diff mode) also detects completion cleanly without printf.
	outDone := make(chan *ExecResult, 1)
	outErr := make(chan error, 1)
	go func() {
		res, err := svc.ExecuteForUser(context.Background(), sessionID, ExecRequest{Command: "uname -r", TimeoutSec: 5})
		if err != nil {
			outErr <- err
			return
		}
		outDone <- res
	}()

	var cmd2 string
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		pReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/bastion-ssh/client/%s/poll?format=text", sessionID), nil)
		pReq.RemoteAddr = "127.0.0.1:55111"
		pReq.Header.Set("X-Bastion-Bridge-Token", svc.BridgeToken())
		pRec := httptest.NewRecorder()
		svc.ServeBridge(pRec, pReq)
		if pRec.Code == http.StatusOK && pRec.Body.Len() > 0 {
			cmd2 = pRec.Body.String()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if strings.TrimSpace(cmd2) != "uname -r" {
		t.Fatalf("expected pure 'uname -r', got %q", cmd2)
	}

	pushReq := httptest.NewRequest(
		http.MethodPost,
		fmt.Sprintf("/api/v1/bastion-ssh/client/%s/output?format=text", sessionID),
		strings.NewReader("[root@master126 ~]# uname -r\n5.10.0-openeuler\n[root@master126 ~]# \n"),
	)
	pushReq.RemoteAddr = "127.0.0.1:55111"
	pushReq.Header.Set("X-Bastion-Bridge-Token", svc.BridgeToken())
	pushRec := httptest.NewRecorder()
	svc.ServeBridge(pushRec, pushReq)
	if pushRec.Code != http.StatusOK {
		t.Fatalf("POST /output failed: code=%d body=%s", pushRec.Code, pushRec.Body.String())
	}

	select {
	case res := <-outDone:
		if !res.OK || strings.TrimSpace(res.Output) != "5.10.0-openeuler" {
			t.Fatalf("unexpected fallback /output exec result: %+v", res)
		}
	case err := <-outErr:
		t.Fatalf("fallback /output exec error: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for fallback /output exec result")
	}

	// 5. Explicit /close marks session closed, removes temp log file, and subsequent polls receive 410 Gone.
	closeReq := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/bastion-ssh/client/%s/close", sessionID), nil)
	closeReq.RemoteAddr = "127.0.0.1:55111"
	closeReq.Header.Set("X-Bastion-Bridge-Token", svc.BridgeToken())
	closeRec := httptest.NewRecorder()
	svc.ServeBridge(closeRec, closeReq)
	if closeRec.Code != http.StatusOK {
		t.Fatalf("POST /close failed: code=%d", closeRec.Code)
	}
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatalf("expected temp log file %q to be removed on close, stat err=%v", logPath, err)
	}

	goneReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/bastion-ssh/client/%s/poll?format=text", sessionID), nil)
	goneReq.RemoteAddr = "127.0.0.1:55111"
	goneReq.Header.Set("X-Bastion-Bridge-Token", svc.BridgeToken())
	goneRec := httptest.NewRecorder()
	svc.ServeBridge(goneRec, goneReq)
	if goneRec.Code != http.StatusGone {
		t.Fatalf("expected 410 Gone after close, got %d", goneRec.Code)
	}
}

func encodeUTF16LEWithBOM(s string) []byte {
	u16 := utf16.Encode([]rune(s))
	out := make([]byte, 2+len(u16)*2)
	out[0] = 0xFF
	out[1] = 0xFE
	for i, v := range u16 {
		binary.LittleEndian.PutUint16(out[2+i*2:], v)
	}
	return out
}

func TestXshellUTF16LELogDecodingAndLivePromptSync(t *testing.T) {
	// 1. Direct chunk-boundary test for UTF-16 LE BOM + CJK characters ("zabbix-agent适配el8").
	raw := encodeUTF16LEWithBOM("[BEGIN] 2026/12/3\r\nzabbix-agent适配el8\r\n")
	var enc string
	var pending []byte
	var assembled bytes.Buffer
	// Feed odd-sized slices (3 bytes at a time) to verify carry-byte handling across boundaries.
	for i := 0; i < len(raw); i += 3 {
		end := i + 3
		if end > len(raw) {
			end = len(raw)
		}
		assembled.Write(decodeLogChunk(&enc, &pending, raw[i:end]))
	}
	if enc != "utf16le" {
		t.Fatalf("expected utf16le encoding, got %q", enc)
	}
	if !strings.Contains(assembled.String(), "zabbix-agent适配el8") {
		t.Fatalf("expected decoded CJK filename, got %q", assembled.String())
	}

	// 2. End-to-end UTF-16 LE Xshell log + live prompt line sync + erase-on-commit.
	svc := NewService(Options{
		DataDir:              t.TempDir(),
		ServerURL:            "http://127.0.0.1:30001",
		RelayHeartbeatWindow: 5 * time.Second,
	})
	defer svc.Close()

	prompt := "[root@master126 ~]# "
	regURL := "/api/v1/bastion-ssh/client/register?format=text&client=xshell&title=10.20.10.126&line=" + url.QueryEscape(prompt)
	regReq := httptest.NewRequest(http.MethodPost, regURL, strings.NewReader("previous output\r\n"))
	regReq.RemoteAddr = "127.0.0.1:55222"
	regReq.Header.Set("X-Bastion-Bridge-Token", svc.BridgeToken())
	regRec := httptest.NewRecorder()
	svc.ServeBridge(regRec, regReq)
	if regRec.Code != http.StatusOK {
		t.Fatalf("register failed: %d %s", regRec.Code, regRec.Body.String())
	}

	var sessionID, logPath string
	for _, line := range strings.Split(regRec.Body.String(), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			if k == "SESSION_ID" {
				sessionID = v
			} else if k == "LOG_PATH" {
				logPath = v
			}
		}
	}
	sess := svc.getSession(sessionID)
	replay, ch, unsub, closed := sess.Subscribe()
	defer unsub()
	if closed {
		t.Fatal("expected open session")
	}
	if !strings.HasSuffix(string(replay), prompt) {
		t.Fatalf("expected Subscribe replay to end with live prompt %q, got %q", prompt, string(replay))
	}

	// Execute pure command via ExecuteForUser while Xshell writes UTF-16 LE output to logPath.
	execDone := make(chan *ExecResult, 1)
	execErr := make(chan error, 1)
	go func() {
		res, err := svc.ExecuteForUser(context.Background(), sessionID, ExecRequest{Command: "ls", TimeoutSec: 5})
		if err != nil {
			execErr <- err
			return
		}
		execDone <- res
	}()

	var cmdPayload string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		pReq := httptest.NewRequest(
			http.MethodGet,
			fmt.Sprintf("/api/v1/bastion-ssh/client/%s/poll?format=text&line=%s", sessionID, url.QueryEscape(prompt+"ls")),
			nil,
		)
		pReq.RemoteAddr = "127.0.0.1:55222"
		pReq.Header.Set("X-Bastion-Bridge-Token", svc.BridgeToken())
		pRec := httptest.NewRecorder()
		svc.ServeBridge(pRec, pReq)
		if pRec.Code == http.StatusOK && pRec.Body.Len() > 0 {
			cmdPayload = pRec.Body.String()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if strings.TrimSpace(cmdPayload) != "ls" {
		t.Fatalf("expected pure 'ls' payload, got %q", cmdPayload)
	}

	utf16Log := encodeUTF16LEWithBOM(
		"[BEGIN] 2026/12/3 12:33:30\r\n" +
			prompt + "ls\r\n" +
			"zabbix-agent适配el8\r\n",
	)
	if err := os.WriteFile(logPath, utf16Log, 0o600); err != nil {
		t.Fatalf("write utf16le log: %v", err)
	}
	// Let tailLogFile ingest UTF-16 LE lines, then drain WS channel and report live prompt via /poll.
	time.Sleep(100 * time.Millisecond)
	for len(ch) > 0 {
		<-ch
	}
	pReq := httptest.NewRequest(
		http.MethodGet,
		fmt.Sprintf("/api/v1/bastion-ssh/client/%s/poll?format=text&line=%s", sessionID, url.QueryEscape(prompt)),
		nil,
	)
	pReq.RemoteAddr = "127.0.0.1:55222"
	pReq.Header.Set("X-Bastion-Bridge-Token", svc.BridgeToken())
	svc.ServeBridge(httptest.NewRecorder(), pReq)

	select {
	case res := <-execDone:
		if !res.OK || !strings.Contains(res.Output, "zabbix-agent适配el8") {
			t.Fatalf("expected clean UTF-16LE decoded output, got %+v", res)
		}
	case err := <-execErr:
		t.Fatalf("ExecuteForUser UTF-16LE failed: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for UTF-16LE command result")
	}

	select {
	case frame := <-ch:
		want := "\r\x1b[2K" + prompt
		if string(frame) != want {
			t.Fatalf("expected live prompt frame on WS subscriber %q, got %q", want, string(frame))
		}
	case <-time.After(time.Second):
		t.Fatal("expected live prompt frame on WS subscriber after committed log output")
	}
}

func TestBastionOnDemandPuttyDownloadEndpoint(t *testing.T) {
	dataDir := t.TempDir()
	called := 0
	svc := NewService(Options{
		DataDir:   dataDir,
		ServerURL: "http://127.0.0.1:30001",
		EnsureBridgeExe: func(_ context.Context, destPath string) (string, error) {
			called++
			if err := os.MkdirAll(filepath.Dir(destPath), 0o700); err != nil {
				return "", err
			}
			fakePE := append([]byte{'M', 'Z'}, make([]byte, 128)...)
			if err := os.WriteFile(destPath, fakePE, 0o755); err != nil {
				return "", err
			}
			return destPath, nil
		},
	})
	defer svc.Close()

	before := svc.StatusSnapshot()
	if installed, _ := before["bridge_exe_installed"].(bool); installed {
		t.Fatalf("expected putty.exe not installed initially, got %+v", before)
	}
	if pathStr, _ := before["bridge_exe_path"].(string); pathStr != "" {
		t.Fatalf("expected empty display path before on-demand download, got %q", pathStr)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/ext/bastion-ssh/bridge/download", nil)
	rec := httptest.NewRecorder()
	svc.ServeExtension(rec, req, "/bridge/download")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /bridge/download, got %d body=%s", rec.Code, rec.Body.String())
	}
	if called != 1 {
		t.Fatalf("expected EnsureBridgeExe called once, got %d", called)
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if installed, _ := resp["bridge_exe_installed"].(bool); !installed {
		t.Fatalf("expected bridge_exe_installed=true, got %+v", resp)
	}
	if gotPath, _ := resp["bridge_exe_path"].(string); !strings.HasSuffix(gotPath, filepath.Join("bastion-ssh", "bin", "putty.exe")) {
		t.Fatalf("unexpected downloaded bridge_exe_path=%q", gotPath)
	}
}
