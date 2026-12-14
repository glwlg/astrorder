package targetfs

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func startInProcessHelperSSHServer(t *testing.T) (addr string, clientCfg *ssh.ClientConfig, closeConns func()) {
	t.Helper()
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	_, clientPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientSigner, err := ssh.NewSignerFromKey(clientPriv)
	if err != nil {
		t.Fatal(err)
	}

	srvCfg := &ssh.ServerConfig{
		NoClientAuth: true,
	}
	srvCfg.AddHostKey(hostSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	var mu sync.Mutex
	var active []net.Conn
	closeAll := func() {
		mu.Lock()
		for _, c := range active {
			_ = c.Close()
		}
		active = nil
		mu.Unlock()
	}
	t.Cleanup(closeAll)

	go func() {
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			active = append(active, raw)
			mu.Unlock()
			go func(c net.Conn) {
				defer c.Close()
				sconn, chans, reqs, err := ssh.NewServerConn(c, srvCfg)
				if err != nil {
					return
				}
				defer sconn.Close()
				go ssh.DiscardRequests(reqs)
				for newChan := range chans {
					if newChan.ChannelType() != "session" {
						_ = newChan.Reject(ssh.UnknownChannelType, "unsupported")
						continue
					}
					ch, chReqs, err := newChan.Accept()
					if err != nil {
						continue
					}
					go func(channel ssh.Channel, requests <-chan *ssh.Request) {
						defer channel.Close()
						for req := range requests {
							if req.Type != "exec" {
								if req.WantReply {
									_ = req.Reply(false, nil)
								}
								continue
							}
							if req.WantReply {
								_ = req.Reply(true, nil)
							}
							serveErr := ServeHelper(context.Background(), channel, channel)
							exitCode := uint32(0)
							if serveErr != nil {
								exitCode = 1
							}
							var statusPayload [4]byte
							binary.BigEndian.PutUint32(statusPayload[:], exitCode)
							_, _ = channel.SendRequest("exit-status", false, statusPayload[:])
							return
						}
					}(ch, chReqs)
				}
			}(raw)
		}
	}()

	cfg := &ssh.ClientConfig{
		User:            "tester",
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(clientSigner)},
		HostKeyCallback: ssh.FixedHostKey(hostSigner.PublicKey()),
		Timeout:         3 * time.Second,
	}
	return ln.Addr().String(), cfg, closeAll
}

func TestSSHPoolMultiplexingAndReconnect(t *testing.T) {
	addr, clientCfg, dropAllServerConns := startInProcessHelperSSHServer(t)
	workspace := t.TempDir()
	samplePath := filepath.Join(workspace, "hello.txt")
	if err := os.WriteFile(samplePath, []byte("fast-multiplexed-ssh"), 0o600); err != nil {
		t.Fatal(err)
	}

	var dials atomic.Int32
	pool := newSSHTargetPool(func(ctx context.Context, _ SSHConfig) (*ssh.Client, error) {
		dials.Add(1)
		return ssh.Dial("tcp", addr, clientCfg)
	})
	defer pool.closeAll()

	host, portStr, _ := net.SplitHostPort(addr)
	var port int
	for _, ch := range portStr {
		port = port*10 + int(ch-'0')
	}

	fsys, err := NewRemote(RemoteOptions{
		Workspace:     workspace,
		AllowedRoots:  []string{workspace},
		Command:       []string{"should-not-spawn-system-ssh"},
		SSH:           &SSHConfig{Host: host, Port: port, User: "tester"},
		RemoteCommand: "exec astrorder-helper --stdio --protocol 1",
		sshPool:       pool,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Run 8 concurrent Stat + Read requests; must multiplex over <= 2 SSH connections.
	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if idx%2 == 0 {
				info, statErr := fsys.Stat(context.Background(), samplePath)
				if statErr != nil {
					errCh <- statErr
					return
				}
				if info.Size != int64(len("fast-multiplexed-ssh")) {
					errCh <- errors.New("unexpected stat size")
				}
			} else {
				res, readErr := fsys.Read(context.Background(), samplePath)
				if readErr != nil {
					errCh <- readErr
					return
				}
				buf := make([]byte, 64)
				n, _ := res.Reader.Read(buf)
				_ = res.Reader.Close()
				if string(buf[:n]) != "fast-multiplexed-ssh" {
					errCh <- errors.New("unexpected file body")
				}
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("pooled ssh op failed: %v", err)
	}

	dialsAfterBurst := dials.Load()
	if dialsAfterBurst < 1 || dialsAfterBurst > sshPoolMaxClientsPerKey {
		t.Fatalf("expected 1..%d SSH dials for 8 concurrent ops, got %d", sshPoolMaxClientsPerKey, dialsAfterBurst)
	}

	// 2. Subsequent sequential ops reuse the existing pooled connection (0 new dials).
	for i := 0; i < 5; i++ {
		if _, err := fsys.Stat(context.Background(), samplePath); err != nil {
			t.Fatalf("warm stat %d failed: %v", i, err)
		}
	}
	if dials.Load() != dialsAfterBurst {
		t.Fatalf("expected 0 new dials on warm requests, dials went %d -> %d", dialsAfterBurst, dials.Load())
	}

	// 3. Drop the underlying server connections and verify transparent reconnect.
	dropAllServerConns()
	time.Sleep(30 * time.Millisecond)
	if _, err := fsys.Stat(context.Background(), samplePath); err != nil {
		t.Fatalf("stat after connection drop failed: %v", err)
	}
	if dials.Load() <= dialsAfterBurst {
		t.Fatalf("expected reconnect dial after connection drop")
	}
}

func TestSSHPoolFallbackRespectsCustomBinary(t *testing.T) {
	if sshPoolEligibleConfig(&SSHConfig{Binary: "/custom/fake-ssh", Host: "127.0.0.1"}) {
		t.Fatal("custom SSH binary must not bypass exec.Command")
	}
	if sshPoolEligibleConfig(&SSHConfig{Alias: "my-alias", Host: "127.0.0.1"}) {
		t.Fatal("SSH config alias must not bypass system ssh")
	}
	if !sshPoolEligibleConfig(&SSHConfig{Host: "127.0.0.1", Port: 22, User: "luwei"}) {
		t.Fatal("standard host+port+user SSH config should be eligible for pooling")
	}
}

func startInProcessExecSSHServer(t *testing.T) (addr string, clientCfg *ssh.ClientConfig) {
	t.Helper()
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	_, clientPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientSigner, err := ssh.NewSignerFromKey(clientPriv)
	if err != nil {
		t.Fatal(err)
	}
	srvCfg := &ssh.ServerConfig{NoClientAuth: true}
	srvCfg.AddHostKey(hostSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				sconn, chans, reqs, err := ssh.NewServerConn(c, srvCfg)
				if err != nil {
					return
				}
				defer sconn.Close()
				go ssh.DiscardRequests(reqs)
				for newChan := range chans {
					if newChan.ChannelType() != "session" {
						_ = newChan.Reject(ssh.UnknownChannelType, "unsupported")
						continue
					}
					ch, chReqs, err := newChan.Accept()
					if err != nil {
						continue
					}
					go func(channel ssh.Channel, requests <-chan *ssh.Request) {
						defer channel.Close()
						for req := range requests {
							if req.Type != "exec" {
								if req.WantReply {
									_ = req.Reply(false, nil)
								}
								continue
							}
							var payload struct{ Command string }
							_ = ssh.Unmarshal(req.Payload, &payload)
							if req.WantReply {
								_ = req.Reply(true, nil)
							}
							exitCode := uint32(0)
							switch {
							case strings.HasPrefix(payload.Command, "echo-stdin"):
								data, _ := io.ReadAll(channel)
								_, _ = channel.Write(append([]byte("STDIN:"), data...))
							case strings.HasPrefix(payload.Command, "fail-42"):
								_, _ = channel.Stderr().Write([]byte("boom"))
								exitCode = 42
							default:
								_, _ = channel.Write([]byte("CMD:" + payload.Command))
							}
							var statusPayload [4]byte
							binary.BigEndian.PutUint32(statusPayload[:], exitCode)
							_, _ = channel.SendRequest("exit-status", false, statusPayload[:])
							return
						}
					}(ch, chReqs)
				}
			}(raw)
		}
	}()

	cfg := &ssh.ClientConfig{
		User:            "tester",
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(clientSigner)},
		HostKeyCallback: ssh.FixedHostKey(hostSigner.PublicKey()),
		Timeout:         3 * time.Second,
	}
	return ln.Addr().String(), cfg
}

func TestSSHPoolRunCommandReusesConnectionAndExitStatus(t *testing.T) {
	addr, clientCfg := startInProcessExecSSHServer(t)
	var dials atomic.Int32
	pool := newSSHTargetPool(func(ctx context.Context, _ SSHConfig) (*ssh.Client, error) {
		dials.Add(1)
		return ssh.Dial("tcp", addr, clientCfg)
	})
	defer pool.closeAll()

	host, portStr, _ := net.SplitHostPort(addr)
	var port int
	for _, ch := range portStr {
		port = port*10 + int(ch-'0')
	}
	cfg := SSHConfig{Host: host, Port: port, User: "tester"}

	res1, err := pool.runCommand(context.Background(), cfg, "hello", nil, 4096, 4096)
	if err != nil || res1.ExitCode != 0 || string(res1.Stdout) != "CMD:hello" {
		t.Fatalf("res1 = %+v, err = %v", res1, err)
	}
	res2, err := pool.runCommand(context.Background(), cfg, "echo-stdin", bytes.NewReader([]byte("payload")), 4096, 4096)
	if err != nil || res2.ExitCode != 0 || string(res2.Stdout) != "STDIN:payload" {
		t.Fatalf("res2 = %+v, err = %v", res2, err)
	}
	res3, err := pool.runCommand(context.Background(), cfg, "fail-42", nil, 4096, 4096)
	if err != nil || res3.ExitCode != 42 || string(res3.Stderr) != "boom" {
		t.Fatalf("res3 = %+v, err = %v", res3, err)
	}
	if got := dials.Load(); got != 1 {
		t.Fatalf("expected 1 reused SSH dial across 3 commands, got %d", got)
	}
}
