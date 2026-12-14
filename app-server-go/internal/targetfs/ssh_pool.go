package targetfs

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/jsoncodec"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

const (
	sshPoolDialTimeout        = 5 * time.Second
	sshPoolKeepAliveInterval  = 25 * time.Second
	sshPoolKeepAliveTimeout   = 5 * time.Second
	sshPoolIdleTTL            = 5 * time.Minute
	sshPoolMaxClientsPerKey   = 2
	sshPoolMaxSessionsPerConn = 6
	sshPoolFallbackCooldown   = 30 * time.Second
)

// errSSHPoolFallback signals that native Go SSH multiplexing cannot handle this
// target configuration (e.g. missing known_hosts entry, encrypted key requiring
// interactive agent, or custom ssh_config) so the caller should transparently
// fall back to spawning the system ssh binary.
var errSSHPoolFallback = errors.New("ssh pool fallback to system ssh")

type sshPoolKey struct {
	host         string
	port         int
	user         string
	identityFile string
}

type sshPooledConn struct {
	key       sshPoolKey
	client    *ssh.Client
	slots     chan struct{}
	mu        sync.Mutex
	active    int
	lastUsed  time.Time
	closed    bool
	stopAlive chan struct{}
}

func newSSHPooledConn(key sshPoolKey, client *ssh.Client, onDead func(*sshPooledConn)) *sshPooledConn {
	pc := &sshPooledConn{
		key:       key,
		client:    client,
		slots:     make(chan struct{}, sshPoolMaxSessionsPerConn),
		lastUsed:  time.Now(),
		stopAlive: make(chan struct{}),
	}
	go pc.keepAliveLoop(onDead)
	return pc
}

func (c *sshPooledConn) keepAliveLoop(onDead func(*sshPooledConn)) {
	ticker := time.NewTicker(sshPoolKeepAliveInterval)
	defer ticker.Stop()
	for {
		select {
		case <-c.stopAlive:
			return
		case <-ticker.C:
			c.mu.Lock()
			idle := c.active == 0 && time.Since(c.lastUsed) >= sshPoolIdleTTL
			closed := c.closed
			c.mu.Unlock()
			if closed {
				return
			}
			if idle {
				onDead(c)
				return
			}
			done := make(chan error, 1)
			go func() {
				_, _, err := c.client.SendRequest("keepalive@openssh.com", true, nil)
				done <- err
			}()
			select {
			case err := <-done:
				if err != nil {
					onDead(c)
					return
				}
			case <-time.After(sshPoolKeepAliveTimeout):
				onDead(c)
				return
			case <-c.stopAlive:
				return
			}
		}
	}
}

func (c *sshPooledConn) tryAcquire() bool {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return false
	}
	select {
	case c.slots <- struct{}{}:
		c.active++
		c.lastUsed = time.Now()
		c.mu.Unlock()
		return true
	default:
		c.mu.Unlock()
		return false
	}
}

func (c *sshPooledConn) acquire(ctx context.Context) bool {
	for {
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return false
		}
		c.mu.Unlock()
		select {
		case c.slots <- struct{}{}:
			c.mu.Lock()
			if c.closed {
				<-c.slots
				c.mu.Unlock()
				return false
			}
			c.active++
			c.lastUsed = time.Now()
			c.mu.Unlock()
			return true
		case <-c.stopAlive:
			return false
		case <-ctx.Done():
			return false
		}
	}
}

func (c *sshPooledConn) release() {
	c.mu.Lock()
	if c.active > 0 {
		c.active--
	}
	c.lastUsed = time.Now()
	c.mu.Unlock()
	select {
	case <-c.slots:
	default:
	}
}

func (c *sshPooledConn) close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	close(c.stopAlive)
	c.mu.Unlock()
	_ = c.client.Close()
}

type sshTargetPool struct {
	mu       sync.Mutex
	conns    map[sshPoolKey][]*sshPooledConn
	dialing  map[sshPoolKey]chan struct{}
	cooldown map[sshPoolKey]time.Time
	dialFn   func(ctx context.Context, cfg SSHConfig) (*ssh.Client, error)
}

var defaultSSHPool = newSSHTargetPool(dialNativeSSH)

func newSSHTargetPool(dialFn func(ctx context.Context, cfg SSHConfig) (*ssh.Client, error)) *sshTargetPool {
	return &sshTargetPool{
		conns:    make(map[sshPoolKey][]*sshPooledConn),
		dialing:  make(map[sshPoolKey]chan struct{}),
		cooldown: make(map[sshPoolKey]time.Time),
		dialFn:   dialFn,
	}
}

func sshPoolEligibleConfig(cfg *SSHConfig) bool {
	if cfg == nil {
		return false
	}
	if strings.TrimSpace(cfg.Alias) != "" || strings.TrimSpace(cfg.ConfigFile) != "" {
		return false
	}
	if strings.TrimSpace(cfg.Host) == "" {
		return false
	}
	bin := strings.TrimSpace(cfg.Binary)
	if bin != "" && bin != "ssh" && !strings.EqualFold(bin, "ssh.exe") {
		return false
	}
	return true
}

func normalizeSSHPoolKey(cfg SSHConfig) (sshPoolKey, SSHConfig, error) {
	port := cfg.Port
	if port <= 0 {
		port = 22
	}
	usr := strings.TrimSpace(cfg.User)
	if usr == "" {
		if cur, err := user.Current(); err == nil && cur != nil {
			usr = cur.Username
			if idx := strings.LastIndexAny(usr, `\/`); idx >= 0 {
				usr = usr[idx+1:]
			}
		}
	}
	if usr == "" {
		return sshPoolKey{}, cfg, errSSHPoolFallback
	}
	norm := cfg
	norm.Port = port
	norm.User = usr
	norm.Host = strings.TrimSpace(cfg.Host)
	norm.IdentityFile = strings.TrimSpace(cfg.IdentityFile)
	if norm.IdentityFile != "" {
		norm.IdentityFile = filepath.Clean(norm.IdentityFile)
	}
	return sshPoolKey{
		host:         norm.Host,
		port:         norm.Port,
		user:         norm.User,
		identityFile: norm.IdentityFile,
	}, norm, nil
}

func (p *sshTargetPool) evict(target *sshPooledConn) {
	if target == nil {
		return
	}
	p.mu.Lock()
	list := p.conns[target.key]
	kept := list[:0]
	for _, item := range list {
		if item != target {
			kept = append(kept, item)
		}
	}
	if len(kept) == 0 {
		delete(p.conns, target.key)
	} else {
		p.conns[target.key] = kept
	}
	p.mu.Unlock()
	target.close()
}

func (p *sshTargetPool) acquireConn(ctx context.Context, key sshPoolKey, cfg SSHConfig) (*sshPooledConn, bool, error) {
	for {
		p.mu.Lock()
		if until, cooling := p.cooldown[key]; cooling {
			if time.Now().Before(until) {
				p.mu.Unlock()
				return nil, false, errSSHPoolFallback
			}
			delete(p.cooldown, key)
		}
		// 1. Try non-blocking acquire on an existing healthy connection.
		for _, conn := range p.conns[key] {
			if conn.tryAcquire() {
				p.mu.Unlock()
				return conn, false, nil
			}
		}
		// 2. Coalesce cold/concurrent dials per target so burst requests multiplex
		//    onto the newly opened connection instead of thundering-herd dialing.
		if waitCh, busy := p.dialing[key]; busy {
			p.mu.Unlock()
			select {
			case <-waitCh:
				continue
			case <-ctx.Done():
				return nil, false, ctx.Err()
			}
		}
		// 3. Dial a fresh multiplexed connection when under per-target cap.
		if len(p.conns[key]) < sshPoolMaxClientsPerKey {
			dialCh := make(chan struct{})
			p.dialing[key] = dialCh
			p.mu.Unlock()

			client, err := p.dialFn(ctx, cfg)
			if err != nil {
				p.mu.Lock()
				if errors.Is(err, errSSHPoolFallback) {
					p.cooldown[key] = time.Now().Add(sshPoolFallbackCooldown)
				}
				delete(p.dialing, key)
				close(dialCh)
				p.mu.Unlock()
				return nil, false, err
			}
			conn := newSSHPooledConn(key, client, p.evict)
			if !conn.tryAcquire() {
				conn.close()
				p.mu.Lock()
				delete(p.dialing, key)
				close(dialCh)
				p.mu.Unlock()
				return nil, false, errSSHPoolFallback
			}
			p.mu.Lock()
			p.conns[key] = append(p.conns[key], conn)
			delete(p.dialing, key)
			close(dialCh)
			p.mu.Unlock()
			return conn, true, nil
		}

		// 4. All connections at max channel concurrency: wait on an existing one.
		existing := append([]*sshPooledConn(nil), p.conns[key]...)
		p.mu.Unlock()

		if len(existing) == 0 {
			return nil, false, errSSHPoolFallback
		}
		if existing[0].acquire(ctx) {
			return existing[0], false, nil
		}
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
	}
}

func (p *sshTargetPool) openSession(ctx context.Context, cfg SSHConfig) (*sshPooledConn, *ssh.Session, error) {
	key, normCfg, err := normalizeSSHPoolKey(cfg)
	if err != nil {
		return nil, nil, err
	}
	for attempt := 0; attempt <= sshPoolMaxClientsPerKey; attempt++ {
		conn, freshlyDialed, err := p.acquireConn(ctx, key, normCfg)
		if err != nil {
			return nil, nil, err
		}
		sess, sessErr := conn.client.NewSession()
		if sessErr == nil {
			return conn, sess, nil
		}
		conn.release()
		p.evict(conn)
		if freshlyDialed || ctx.Err() != nil {
			return nil, nil, errSSHPoolFallback
		}
	}
	return nil, nil, errSSHPoolFallback
}

func (p *sshTargetPool) closeAll() {
	p.mu.Lock()
	var all []*sshPooledConn
	for _, list := range p.conns {
		all = append(all, list...)
	}
	p.conns = make(map[sshPoolKey][]*sshPooledConn)
	p.mu.Unlock()
	for _, conn := range all {
		conn.close()
	}
}

func dialNativeSSH(ctx context.Context, cfg SSHConfig) (*ssh.Client, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return nil, errSSHPoolFallback
	}
	sshDir := filepath.Join(home, ".ssh")

	// Strict host key verification via known_hosts; never skip verification.
	var knownHostFiles []string
	for _, name := range []string{"known_hosts", "known_hosts2"} {
		candidate := filepath.Join(sshDir, name)
		if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
			knownHostFiles = append(knownHostFiles, candidate)
		}
	}
	if len(knownHostFiles) == 0 {
		return nil, errSSHPoolFallback
	}
	hostKeyCallback, err := knownhosts.New(knownHostFiles...)
	if err != nil {
		return nil, errSSHPoolFallback
	}

	authMethods, closeAgent := loadNativeSSHAuthMethods(sshDir, cfg.IdentityFile)
	if closeAgent != nil {
		defer closeAgent()
	}
	if len(authMethods) == 0 {
		return nil, errSSHPoolFallback
	}

	clientCfg := &ssh.ClientConfig{
		User:            cfg.User,
		Auth:            authMethods,
		HostKeyCallback: hostKeyCallback,
		Timeout:         sshPoolDialTimeout,
	}

	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	dialer := &net.Dialer{
		Timeout:   sshPoolDialTimeout,
		KeepAlive: 30 * time.Second,
	}
	dialCtx, cancel := context.WithTimeout(ctx, sshPoolDialTimeout)
	defer cancel()
	rawConn, err := dialer.DialContext(dialCtx, "tcp", addr)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errSSHPoolFallback
	}
	// Honor dial deadline during SSH handshake.
	_ = rawConn.SetDeadline(time.Now().Add(sshPoolDialTimeout))
	sshConn, chans, reqs, err := ssh.NewClientConn(rawConn, addr, clientCfg)
	if err != nil {
		_ = rawConn.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errSSHPoolFallback
	}
	_ = rawConn.SetDeadline(time.Time{})
	return ssh.NewClient(sshConn, chans, reqs), nil
}

func loadNativeSSHAuthMethods(sshDir, identityFile string) ([]ssh.AuthMethod, func()) {
	var signers []ssh.Signer
	tryKey := func(path string) {
		raw, err := os.ReadFile(path)
		if err != nil || len(raw) == 0 {
			return
		}
		signer, err := ssh.ParsePrivateKey(raw)
		if err != nil {
			return
		}
		signers = append(signers, signer)
	}
	if identityFile != "" {
		tryKey(identityFile)
	} else {
		for _, name := range []string{"id_ed25519", "id_ecdsa", "id_rsa"} {
			tryKey(filepath.Join(sshDir, name))
		}
	}

	var methods []ssh.AuthMethod
	if len(signers) > 0 {
		methods = append(methods, ssh.PublicKeys(signers...))
	}

	var closer func()
	if sock := strings.TrimSpace(os.Getenv("SSH_AUTH_SOCK")); sock != "" {
		if conn, err := net.DialTimeout("unix", sock, time.Second); err == nil {
			agentClient := agent.NewClient(conn)
			methods = append(methods, ssh.PublicKeysCallback(agentClient.Signers))
			closer = func() { _ = conn.Close() }
		}
	}
	return methods, closer
}

func (r *remoteFileSystem) startOnceSSH(ctx context.Context, request Request, payload io.Reader) (Response, io.ReadCloser, error) {
	pool := r.sshPool
	if pool == nil {
		pool = defaultSSHPool
	}
	conn, session, err := pool.openSession(ctx, *r.sshConfig)
	if err != nil {
		return Response{}, nil, err
	}

	cleanupOnError := func() {
		_ = session.Close()
		conn.release()
	}

	stdin, err := session.StdinPipe()
	if err != nil {
		cleanupOnError()
		return Response{}, nil, errSSHPoolFallback
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		cleanupOnError()
		return Response{}, nil, errSSHPoolFallback
	}
	var stderr synchronizedBuffer
	session.Stderr = &stderr

	if err := session.Start(r.remoteCommand); err != nil {
		cleanupOnError()
		pool.evict(conn)
		return Response{}, nil, errSSHPoolFallback
	}

	doneCtx := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = session.Close()
		case <-doneCtx:
		}
	}()
	finishOnError := func() {
		close(doneCtx)
		_ = session.Close()
		_ = session.Wait()
		conn.release()
	}

	encoded, err := jsoncodec.Marshal(request)
	if err != nil {
		finishOnError()
		return Response{}, nil, err
	}
	writeResult := make(chan error, 1)
	go func() {
		_, writeErr := stdin.Write(append(encoded, '\n'))
		if writeErr == nil && payload != nil {
			_, writeErr = copyContext(ctx, stdin, payload)
		}
		closeErr := stdin.Close()
		// A fast helper may finish sending its response and close the SSH channel
		// before CloseWrite() executes; treat a post-write EOF on Close as benign.
		if writeErr == nil && errors.Is(closeErr, io.EOF) {
			closeErr = nil
		}
		writeResult <- errors.Join(writeErr, closeErr)
	}()

	buffered := bufio.NewReaderSize(stdout, 64*1024)
	line, err := readJSONLine(buffered, maxHelperResponseHeader)
	if err != nil {
		finishOnError()
		if ctx.Err() == nil && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)) {
			pool.evict(conn)
		}
		return Response{}, nil, helperTransportError(err, stderr.String())
	}
	if err := <-writeResult; err != nil {
		finishOnError()
		return Response{}, nil, statusError(err, 502, "helper_request_failed", "Target helper request failed")
	}
	var response Response
	if err := jsoncodec.Unmarshal(line, &response); err != nil {
		finishOnError()
		return Response{}, nil, errorf(502, "invalid_helper_response", "Target helper returned an invalid response", err)
	}
	if response.Version != ProtocolVersion {
		finishOnError()
		return Response{}, nil, errorf(502, "helper_version_mismatch", "Target helper protocol version does not match", nil)
	}
	if !response.OK {
		finishOnError()
		if response.Error == nil {
			return Response{}, nil, errorf(502, "helper_failed", "Target helper failed without error detail", nil)
		}
		return Response{}, nil, response.Error
	}

	reader := &sshSessionReadCloser{
		reader:    buffered,
		session:   session,
		conn:      conn,
		doneCtx:   doneCtx,
		stderr:    &stderr,
		remaining: response.PayloadSize,
	}
	return response, reader, nil
}

type sshSessionReadCloser struct {
	reader    *bufio.Reader
	session   *ssh.Session
	conn      *sshPooledConn
	doneCtx   chan struct{}
	stderr    *synchronizedBuffer
	remaining int64
	complete  bool
	closed    bool
}

func (r *sshSessionReadCloser) finish() error {
	if r.closed {
		return nil
	}
	r.closed = true
	close(r.doneCtx)
	err := r.session.Wait()
	_ = r.session.Close()
	r.conn.release()
	if err != nil {
		return helperTransportError(err, r.stderr.String())
	}
	return nil
}

func (r *sshSessionReadCloser) Read(buffer []byte) (int, error) {
	if r.closed {
		return 0, fs.ErrClosed
	}
	if r.remaining == 0 {
		r.complete = true
		if err := r.finish(); err != nil {
			return 0, err
		}
		return 0, io.EOF
	}
	if r.remaining > 0 && int64(len(buffer)) > r.remaining {
		buffer = buffer[:r.remaining]
	}
	length, err := r.reader.Read(buffer)
	if r.remaining > 0 {
		r.remaining -= int64(length)
		if r.remaining == 0 {
			r.complete = true
			if finishErr := r.finish(); finishErr != nil && err == nil {
				err = finishErr
			} else if err == nil {
				err = io.EOF
			}
		}
	}
	if errors.Is(err, io.EOF) {
		r.complete = r.remaining <= 0
		if r.complete && !r.closed {
			if finishErr := r.finish(); finishErr != nil {
				return length, finishErr
			}
		}
	}
	return length, err
}

func (r *sshSessionReadCloser) Close() error {
	if r.closed {
		return nil
	}
	if !r.complete {
		_ = r.session.Close()
	}
	return r.finish()
}

func buildPOSIXShellCommand(script string, args ...string) string {
	parts := make([]string, 0, 4+len(args))
	parts = append(parts, "sh", "-c", quotePOSIX(script), "astrorder-helper-setup")
	for _, arg := range args {
		parts = append(parts, quotePOSIX(arg))
	}
	return strings.Join(parts, " ")
}

// RunPooledSSHCommand runs remoteCommand over the persistent multiplexed SSH pool
// when cfg is eligible. When usedPool is false, the caller should fall back to
// invoking the system ssh binary.
func RunPooledSSHCommand(ctx context.Context, cfg SSHConfig, input io.Reader, remoteCommand string, maxStdoutBytes int) (ShellResult, bool, error) {
	if !sshPoolEligibleConfig(&cfg) {
		return ShellResult{}, false, nil
	}
	if maxStdoutBytes <= 0 {
		maxStdoutBytes = shellOutputLimit
	}
	res, err := defaultSSHPool.runCommand(ctx, cfg, remoteCommand, input, maxStdoutBytes, 64*1024)
	if err != nil {
		if errors.Is(err, errSSHPoolFallback) {
			return ShellResult{}, false, nil
		}
		return ShellResult{}, true, err
	}
	return res, true, nil
}

func (p *sshTargetPool) runCommand(ctx context.Context, cfg SSHConfig, remoteCommand string, input io.Reader, stdoutLimit, stderrLimit int) (ShellResult, error) {
	if !sshPoolEligibleConfig(&cfg) {
		return ShellResult{}, errSSHPoolFallback
	}
	if stdoutLimit <= 0 {
		stdoutLimit = shellOutputLimit
	}
	if stderrLimit <= 0 {
		stderrLimit = 64 * 1024
	}
	conn, session, err := p.openSession(ctx, cfg)
	if err != nil {
		return ShellResult{}, err
	}

	if input != nil {
		session.Stdin = input
	}
	stdout := &capWriter{limit: stdoutLimit}
	stderr := &capWriter{limit: stderrLimit}
	session.Stdout = stdout
	session.Stderr = stderr

	doneCtx := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = session.Close()
		case <-doneCtx:
		}
	}()

	runErr := session.Run(remoteCommand)
	close(doneCtx)
	_ = session.Close()
	conn.release()

	if ctx.Err() != nil {
		return ShellResult{}, errorf(504, "shell_timeout", "Remote command timed out", ctx.Err())
	}

	var exitErr *ssh.ExitError
	switch {
	case runErr == nil:
	case errors.As(runErr, &exitErr):
	default:
		p.evict(conn)
		return ShellResult{}, errSSHPoolFallback
	}

	if stdout.truncated {
		return ShellResult{}, errorf(502, "shell_output_too_large", "Remote command produced too much output", nil)
	}
	res := ShellResult{
		Stdout: bytes.Clone(stdout.buffer.Bytes()),
		Stderr: bytes.Clone(stderr.buffer.Bytes()),
	}
	if exitErr != nil {
		res.ExitCode = exitErr.ExitStatus()
	}
	return res, nil
}

var _ = fmt.Sprintf
