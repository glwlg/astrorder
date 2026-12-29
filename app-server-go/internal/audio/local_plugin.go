package audio

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/store"
	"golang.org/x/net/http/httpproxy"
)

const (
	ModelName            = "Confucius4-R2T2-Q8_0.gguf"
	MMProjName           = "mmproj-Confucius4-R2T2-Q8_0.gguf"
	EnabledKey           = "plugin:r2t2:enabled"
	ModelBase            = "https://huggingface.co/netease-youdao/Confucius4-R2T2-GGUF/resolve/main/"
	RuntimeVersion       = "b13146"
	runtimeVersionFile   = ".runtime-version"
	RuntimeURL           = "https://github.com/ggml-org/llama.cpp/releases/download/" + RuntimeVersion + "/llama-" + RuntimeVersion + "-bin-win-vulkan-x64.zip"
	DarwinArm64Runtime   = "https://github.com/ggml-org/llama.cpp/releases/download/" + RuntimeVersion + "/llama-" + RuntimeVersion + "-bin-macos-arm64.tar.gz"
	DarwinAmd64Runtime   = "https://github.com/ggml-org/llama.cpp/releases/download/" + RuntimeVersion + "/llama-" + RuntimeVersion + "-bin-macos-x64.tar.gz"
	DefaultCNHFMirror    = "https://hf-mirror.com"
	DefaultCNGitHubProxy = "https://ghfast.top"
	modelRepoSuffix      = "/netease-youdao/Confucius4-R2T2-GGUF/resolve/main/"
	prefToolchainNetwork = "toolchain:network"
	DefaultIdleTimeout   = 20 * time.Minute
	maxServerLogBytes    = 5 * 1024 * 1024
)

type LocalR2T2Manager struct {
	store          *store.Store
	resourceDir    string
	runtimeDir     string
	modelDir       string
	serverPath     string
	modelPath      string
	mmprojPath     string
	httpClient     *http.Client
	processFactory ProcessFactory
	appCtx         context.Context
	idleTimeout    time.Duration

	mu            sync.RWMutex
	inferenceMu   sync.Mutex
	cancel        context.CancelFunc
	workerRunning bool
	workerDone    chan struct{}
	workerWg      sync.WaitGroup
	cmd           *exec.Cmd
	processExit   chan struct{}
	port          int
	state         string // disabled, starting, installing, running, stopping, error
	sleeping      bool
	lastUsedAt    time.Time
	activeOps     int
	errText       string
	progress      *float64
	enabled       bool
}

func newLocalR2T2Manager(opts Options, appCtx context.Context) (*LocalR2T2Manager, error) {
	resourceDir := opts.ResourceDir
	if resourceDir == "" {
		if env := os.Getenv("ASTRORDER_R2T2_DIR"); env != "" {
			resourceDir = env
		} else {
			local := os.Getenv("LOCALAPPDATA")
			if local == "" {
				if runtime.GOOS == "darwin" {
					if cfgDir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
						local = cfgDir
					}
				}
				if local == "" {
					home, _ := os.UserHomeDir()
					if runtime.GOOS == "darwin" {
						local = filepath.Join(home, "Library", "Application Support")
					} else if runtime.GOOS == "windows" {
						local = filepath.Join(home, "AppData", "Local")
					} else {
						local = filepath.Join(home, ".local", "share")
					}
				}
			}
			resourceDir = filepath.Join(local, "Astrorder", "plugins", "r2t2")
		}
	}

	runtimeDir := filepath.Join(resourceDir, "runtime")
	modelDir := filepath.Join(resourceDir, "models")
	exeName := "llama-server"
	if runtime.GOOS == "windows" {
		exeName = "llama-server.exe"
	}
	serverPath := filepath.Join(runtimeDir, exeName)
	modelPath := filepath.Join(modelDir, ModelName)
	mmprojPath := filepath.Join(modelDir, MMProjName)

	idleTimeout := resolveIdleTimeout(opts.IdleTimeout)

	m := &LocalR2T2Manager{
		store:          opts.Store,
		resourceDir:    resourceDir,
		runtimeDir:     runtimeDir,
		modelDir:       modelDir,
		serverPath:     serverPath,
		modelPath:      modelPath,
		mmprojPath:     mmprojPath,
		httpClient:     opts.HTTPClient,
		processFactory: opts.ProcessFactory,
		appCtx:         appCtx,
		idleTimeout:    idleTimeout,
		state:          "disabled",
	}

	enabled, err := m.readEnabled(appCtx)
	if err != nil {
		// Log or record read error
		m.errText = fmt.Sprintf("读取插件状态失败: %v", err)
	}
	m.enabled = enabled
	return m, nil
}

func (m *LocalR2T2Manager) readEnabled(ctx context.Context) (bool, error) {
	if m.store == nil {
		return false, nil
	}
	pref, err := m.store.GetPreference(ctx, EnabledKey)
	if err != nil {
		return false, err
	}
	if !pref.Exists || pref.Value == nil {
		return false, nil
	}
	if b, ok := pref.Value.(bool); ok {
		return b, nil
	}
	return false, nil
}

func (m *LocalR2T2Manager) persistEnabled(ctx context.Context, val bool) error {
	if m.store == nil {
		return nil
	}
	return m.store.SetPreference(ctx, EnabledKey, val, true)
}

func (m *LocalR2T2Manager) Restore(ctx context.Context) error {
	m.mu.RLock()
	en := m.enabled
	m.mu.RUnlock()
	if !en {
		return nil
	}

	// Verify resources exist. On startup, do NOT trigger implicit multi-gigabyte downloads.
	available := fileExists(m.serverPath) && fileExists(m.modelPath) && fileExists(m.mmprojPath)
	if !available {
		m.mu.Lock()
		m.state = "error"
		m.errText = "本地语音模型资源未下载，请在设置中手动启用以下载资源。"
		m.mu.Unlock()
		return errors.New(m.errText)
	}

	return m.Enable(false, false)
}

func (m *LocalR2T2Manager) Enable(wait bool, persist bool) error {
	if m.appCtx.Err() != nil {
		return errors.New("服务已关闭。")
	}

	persisted := false
	for {
		m.mu.Lock()
		if persist && !persisted {
			if err := m.persistEnabled(m.appCtx, true); err != nil {
				m.mu.Unlock()
				return fmt.Errorf("保存配置失败: %w", err)
			}
			persisted = true
		}
		m.enabled = true

		if m.workerRunning {
			if m.sleeping && m.workerDone != nil {
				waitCh := m.workerDone
				m.mu.Unlock()
				select {
				case <-waitCh:
					continue
				case <-m.appCtx.Done():
					return errors.New("服务已关闭。")
				}
			}
			m.mu.Unlock()
			if wait {
				return m.waitForRunning(180 * time.Second)
			}
			return nil
		}

		ctx, cancel := context.WithCancel(m.appCtx)
		doneCh := make(chan struct{})
		m.cancel = cancel
		m.state = "starting"
		m.sleeping = false
		m.lastUsedAt = time.Now()
		m.errText = ""
		m.workerRunning = true
		m.workerDone = doneCh
		m.workerWg.Add(1)
		m.mu.Unlock()

		readyChan := make(chan error, 1)
		go m.startWorker(ctx, readyChan, doneCh)

		if wait {
			select {
			case err := <-readyChan:
				return err
			case <-time.After(180 * time.Second):
				return errors.New("本地语音模型启动超时。")
			}
		}
		return nil
	}
}

func (m *LocalR2T2Manager) waitForRunning(timeout time.Duration) error {
	return m.waitForRunningCtx(m.appCtx, timeout)
}

func (m *LocalR2T2Manager) waitForRunningCtx(ctx context.Context, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		m.mu.RLock()
		st := m.state
		sleeping := m.sleeping
		errTxt := m.errText
		m.mu.RUnlock()
		if st == "running" && !sleeping {
			return nil
		}
		if st == "error" {
			if errTxt != "" {
				return errors.New(errTxt)
			}
			return errors.New("本地语音模型启动失败。")
		}
		if st == "disabled" {
			return errors.New("R2T2 本地流式听写插件未运行。")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	return errors.New("本地语音模型启动超时。")
}

// BeginActivity marks an active voice stream or transcription operation so llama-server
// does not enter idle sleep mid-session. Call the returned release function when done.
func (m *LocalR2T2Manager) BeginActivity() func() {
	if m == nil {
		return func() {}
	}
	m.mu.Lock()
	m.activeOps++
	m.lastUsedAt = time.Now()
	m.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			m.mu.Lock()
			if m.activeOps > 0 {
				m.activeOps--
			}
			m.lastUsedAt = time.Now()
			m.mu.Unlock()
		})
	}
}

// EnsureRunning guarantees the local llama-server is running, transparently waking it
// if it was previously unloaded due to idle sleep.
func (m *LocalR2T2Manager) EnsureRunning(ctx context.Context) error {
	if m == nil {
		return errors.New("R2T2 本地流式听写插件未运行。")
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if m.appCtx.Err() != nil {
			return errors.New("服务已关闭。")
		}

		m.mu.Lock()
		if m.state == "running" && !m.sleeping && m.port > 0 {
			if m.processExit != nil {
				select {
				case <-m.processExit:
					m.state = "error"
					m.errText = "本地语音服务意外退出。"
					m.cmd = nil
					m.processExit = nil
					m.port = 0
					m.mu.Unlock()
					return errors.New("R2T2 本地流式听写插件未运行。")
				default:
				}
			}
			m.lastUsedAt = time.Now()
			m.mu.Unlock()
			return nil
		}
		if !m.enabled {
			m.mu.Unlock()
			return errors.New("R2T2 本地流式听写插件未运行。")
		}
		if m.sleeping {
			if m.workerRunning && m.workerDone != nil {
				waitCh := m.workerDone
				m.mu.Unlock()
				select {
				case <-waitCh:
					continue
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			wctx, cancel := context.WithCancel(m.appCtx)
			doneCh := make(chan struct{})
			m.cancel = cancel
			m.state = "starting"
			m.sleeping = false
			m.lastUsedAt = time.Now()
			m.errText = ""
			m.workerRunning = true
			m.workerDone = doneCh
			m.workerWg.Add(1)
			m.mu.Unlock()

			readyChan := make(chan error, 1)
			go m.startWorker(wctx, readyChan, doneCh)

			select {
			case err := <-readyChan:
				return err
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(180 * time.Second):
				return errors.New("本地语音模型启动超时。")
			}
		}
		if m.workerRunning && (m.state == "starting" || m.state == "installing") {
			m.mu.Unlock()
			return m.waitForRunningCtx(ctx, 180*time.Second)
		}
		m.mu.Unlock()
		return errors.New("R2T2 本地流式听写插件未运行。")
	}
}

func (m *LocalR2T2Manager) Disable() error {
	m.mu.Lock()
	if err := m.persistEnabled(m.appCtx, false); err != nil {
		m.mu.Unlock()
		return fmt.Errorf("保存配置失败: %w", err)
	}
	m.enabled = false
	m.sleeping = false
	if m.cancel != nil {
		m.cancel()
	}
	cmd := m.cmd
	exitCh := m.processExit
	m.cmd = nil
	m.processExit = nil
	m.port = 0
	m.state = "disabled"
	m.errText = ""
	m.progress = nil
	m.mu.Unlock()

	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
		if exitCh != nil {
			select {
			case <-exitCh:
			case <-time.After(5 * time.Second):
			}
		}
	}

	// Wait for worker goroutine to exit
	m.workerWg.Wait()
	return nil
}

func (m *LocalR2T2Manager) Close(ctx context.Context) error {
	m.mu.Lock()
	m.sleeping = false
	if m.cancel != nil {
		m.cancel()
	}
	cmd := m.cmd
	exitCh := m.processExit
	m.cmd = nil
	m.processExit = nil
	m.port = 0
	m.state = "disabled"
	m.mu.Unlock()

	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
		if exitCh != nil {
			select {
			case <-exitCh:
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
			}
		}
	}

	workerDone := make(chan struct{})
	go func() {
		m.workerWg.Wait()
		close(workerDone)
	}()

	select {
	case <-workerDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *LocalR2T2Manager) IsHealthy(ctx context.Context) bool {
	m.mu.RLock()
	port := m.port
	st := m.state
	m.mu.RUnlock()

	if st != "running" || port == 0 {
		return false
	}

	checkURL := fmt.Sprintf("http://127.0.0.1:%d/health", port)
	client := m.httpClient
	if client == nil {
		client = &http.Client{
			Timeout:   1 * time.Second,
			Transport: &http.Transport{Proxy: nil},
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, checkURL, nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func (m *LocalR2T2Manager) Status() map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()

	available := fileExists(m.serverPath) && fileExists(m.modelPath) && fileExists(m.mmprojPath)
	var pid *int

	// Verify actual process monitor status
	if m.cmd != nil && m.cmd.Process != nil && m.processExit != nil {
		select {
		case <-m.processExit:
			// Process exited already
			if m.state == "running" {
				m.state = "error"
				m.errText = "本地语音服务意外退出。"
			}
			m.cmd = nil
			m.processExit = nil
			m.port = 0
		default:
			p := m.cmd.Process.Pid
			pid = &p
		}
	}

	result := map[string]any{
		"id":        "r2t2-local-voice",
		"name":      "R2T2 本地流式听写",
		"enabled":   m.enabled,
		"state":     m.state,
		"sleeping":  m.sleeping,
		"available": available,
		"progress":  m.progress,
		"error":     nil,
		"pid":       pid,
		"device":    "Vulkan0",
		"model":     ModelName,
	}
	if m.errText != "" {
		result["error"] = m.errText
	}
	return result
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

func resolveIdleTimeout(opt time.Duration) time.Duration {
	if opt < 0 {
		return 0
	}
	if opt > 0 {
		return opt
	}
	if raw := strings.TrimSpace(os.Getenv("ASTRORDER_R2T2_IDLE_TIMEOUT")); raw != "" {
		switch strings.ToLower(raw) {
		case "0", "off", "false", "disabled", "none":
			return 0
		}
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			return d
		}
	}
	return DefaultIdleTimeout
}

func openServerLog(logPath string) (*os.File, error) {
	if info, err := os.Stat(logPath); err == nil && info.Size() >= maxServerLogBytes {
		oldPath := logPath + ".old"
		_ = os.Remove(oldPath)
		_ = os.Rename(logPath, oldPath)
	}
	return os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
}

func (m *LocalR2T2Manager) startWorker(ctx context.Context, readyChan chan<- error, doneCh chan struct{}) {
	defer func() {
		m.mu.Lock()
		if m.workerDone == doneCh {
			m.workerRunning = false
			m.workerDone = nil
		}
		m.mu.Unlock()
		close(doneCh)
		m.workerWg.Done()
	}()

	setWorkerErr := func(err error) {
		m.mu.Lock()
		if !m.enabled || ctx.Err() != nil {
			m.state = "disabled"
			m.errText = ""
		} else {
			m.state = "error"
			m.errText = err.Error()
		}
		m.sleeping = false
		m.mu.Unlock()
		readyChan <- err
	}

	err := m.ensureResources(ctx)
	if err != nil {
		setWorkerErr(err)
		return
	}

	select {
	case <-ctx.Done():
		setWorkerErr(ctx.Err())
		return
	default:
	}

	port, err := findFreePort()
	if err != nil {
		setWorkerErr(err)
		return
	}

	_ = os.MkdirAll(m.resourceDir, 0o755)
	args := []string{
		"-m", m.modelPath,
		"--mmproj", m.mmprojPath,
		"--device", "Vulkan0",
		"--mmproj-device", "Vulkan0",
		"-ngl", "99",
		"--host", "127.0.0.1",
		"--port", fmt.Sprintf("%d", port),
		"--parallel", "1",
		"--ctx-size", "4096",
		"--cache-ram", "0",
	}

	var cmd *exec.Cmd
	if m.processFactory != nil {
		cmd, err = m.processFactory(ctx, m.serverPath, args...)
		if err != nil {
			setWorkerErr(err)
			return
		}
	} else {
		cmd = exec.CommandContext(ctx, m.serverPath, args...)
		cmd.Dir = m.runtimeDir
		configurePlatformProcess(cmd)
	}

	logFile, _ := openServerLog(filepath.Join(m.resourceDir, "llama-server.log"))
	if logFile != nil {
		defer logFile.Close()
		cmd.Stdout = logFile
		cmd.Stderr = logFile
	}

	releaseOwner, err := startPlatformProcess(cmd)
	if err != nil {
		setWorkerErr(err)
		return
	}

	exitCh := make(chan struct{})

	m.mu.Lock()
	if !m.enabled || ctx.Err() != nil {
		m.state = "disabled"
		m.sleeping = false
		m.errText = ""
		m.mu.Unlock()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
		if releaseOwner != nil {
			releaseOwner()
		}
		readyChan <- errors.New("启动已取消。")
		return
	}
	m.cmd = cmd
	m.processExit = exitCh
	m.port = port
	m.state = "starting"
	m.sleeping = false
	m.mu.Unlock()

	// Wait for process exit in background monitor (only monitor calls cmd.Wait)
	go func() {
		defer close(exitCh)
		if releaseOwner != nil {
			defer releaseOwner()
		}
		_ = cmd.Wait()

		m.mu.Lock()
		if m.cmd == cmd {
			if m.state == "running" && !m.sleeping {
				m.state = "error"
				m.errText = "本地语音服务意外退出。"
			}
			m.cmd = nil
			m.processExit = nil
			m.port = 0
		}
		m.mu.Unlock()
	}()

	// Wait until ready
	err = m.waitUntilReady(ctx, port)
	if err != nil {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		<-exitCh
		setWorkerErr(err)
		return
	}

	m.mu.Lock()
	if !m.enabled || ctx.Err() != nil {
		m.state = "disabled"
		m.sleeping = false
		m.errText = ""
		m.mu.Unlock()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		<-exitCh
		readyChan <- errors.New("启动已取消。")
		return
	}
	m.state = "running"
	m.sleeping = false
	m.lastUsedAt = time.Now()
	m.progress = nil
	m.mu.Unlock()
	readyChan <- nil

	var idleTicker *time.Ticker
	var idleTickCh <-chan time.Time
	if m.idleTimeout > 0 {
		interval := m.idleTimeout / 4
		if interval < 20*time.Millisecond {
			interval = 20 * time.Millisecond
		}
		if interval > 30*time.Second {
			interval = 30 * time.Second
		}
		idleTicker = time.NewTicker(interval)
		defer idleTicker.Stop()
		idleTickCh = idleTicker.C
	}

	// Keep worker goroutine alive until process exits, context cancelled, or idle timeout triggers sleep.
	for {
		select {
		case <-exitCh:
			return
		case <-ctx.Done():
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			<-exitCh
			return
		case <-idleTickCh:
			m.mu.Lock()
			shouldSleep := m.enabled &&
				m.state == "running" &&
				!m.sleeping &&
				m.activeOps == 0 &&
				m.cmd == cmd &&
				time.Since(m.lastUsedAt) >= m.idleTimeout
			if shouldSleep {
				m.sleeping = true
				m.cmd = nil
				m.processExit = nil
				m.port = 0
			}
			m.mu.Unlock()
			if shouldSleep {
				if cmd.Process != nil {
					_ = cmd.Process.Kill()
				}
				<-exitCh
				return
			}
		}
	}
}

func (m *LocalR2T2Manager) waitUntilReady(ctx context.Context, port int) error {
	deadline := time.Now().Add(120 * time.Second)
	checkURL := fmt.Sprintf("http://127.0.0.1:%d/health", port)
	client := &http.Client{
		Timeout:   1 * time.Second,
		Transport: &http.Transport{Proxy: nil},
	}

	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return errors.New("启动已取消。")
		default:
		}

		m.mu.RLock()
		cmd := m.cmd
		exited := m.processExit
		m.mu.RUnlock()
		if cmd == nil {
			return errors.New("llama.cpp 服务在模型加载期间退出。")
		}
		select {
		case <-exited:
			return errors.New("llama.cpp 服务在模型加载期间退出。")
		default:
		}

		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, checkURL, nil)
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}

		time.Sleep(250 * time.Millisecond)
	}
	return errors.New("本地语音模型加载超时。")
}

type downloadNetworkConfig struct {
	ProxyURL        string
	Mirror          string
	HFEndpoint      string
	GitHubMirror    string
	ModelBaseURL    string
	RuntimeOverride string
}

func (m *LocalR2T2Manager) resolveDownloadNetworkConfig(ctx context.Context) downloadNetworkConfig {
	cfg := downloadNetworkConfig{}

	// 1. Read unified Astrorder toolchain network settings (default + local override).
	if m.store != nil {
		if pref, err := m.store.GetPreference(ctx, prefToolchainNetwork); err == nil && pref.Exists && pref.Value != nil {
			if raw, err := json.Marshal(pref.Value); err == nil {
				var parsed struct {
					Default struct {
						ProxyURL string `json:"proxy_url"`
						Mirror   string `json:"mirror"`
					} `json:"default"`
					ByEnvironment map[string]struct {
						ProxyURL string `json:"proxy_url"`
						Mirror   string `json:"mirror"`
					} `json:"by_environment"`
				}
				if json.Unmarshal(raw, &parsed) == nil {
					cfg.ProxyURL = strings.TrimSpace(parsed.Default.ProxyURL)
					cfg.Mirror = strings.TrimSpace(parsed.Default.Mirror)
					if localNet, ok := parsed.ByEnvironment["local"]; ok {
						if p := strings.TrimSpace(localNet.ProxyURL); p != "" {
							cfg.ProxyURL = p
						}
						if mir := strings.TrimSpace(localNet.Mirror); mir != "" {
							cfg.Mirror = mir
						}
					}
				}
			}
		}

		// 2. Optional R2T2-specific plugin config overrides under plugins:config.
		if pref, err := m.store.GetPreference(ctx, store.PrefPluginsConfig); err == nil && pref.Exists && pref.Value != nil {
			if allCfg, ok := pref.Value.(map[string]any); ok {
				for _, key := range []string{"r2t2", "r2t2-local-voice"} {
					sub, ok := allCfg[key].(map[string]any)
					if !ok {
						continue
					}
					if v, ok := sub["proxy_url"].(string); ok && strings.TrimSpace(v) != "" {
						cfg.ProxyURL = strings.TrimSpace(v)
					}
					if v, ok := sub["mirror"].(string); ok && strings.TrimSpace(v) != "" {
						cfg.Mirror = strings.TrimSpace(v)
					}
					if v, ok := sub["hf_endpoint"].(string); ok && strings.TrimSpace(v) != "" {
						cfg.HFEndpoint = strings.TrimSpace(v)
					}
					if v, ok := sub["github_mirror"].(string); ok && strings.TrimSpace(v) != "" {
						cfg.GitHubMirror = strings.TrimSpace(v)
					}
				}
			}
		}
	}

	// 3. Environment variable fallbacks / explicit mirror overrides.
	if cfg.ProxyURL == "" {
		cfg.ProxyURL = strings.TrimSpace(os.Getenv("ASTRORDER_PROXY_URL"))
	}
	if cfg.Mirror == "" {
		cfg.Mirror = strings.TrimSpace(os.Getenv("ASTRORDER_MIRROR"))
	}
	for _, envKey := range []string{"ASTRORDER_HF_ENDPOINT", "HF_ENDPOINT"} {
		if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
			cfg.HFEndpoint = v
			break
		}
	}
	for _, envKey := range []string{"ASTRORDER_GITHUB_MIRROR", "GITHUB_MIRROR", "GH_PROXY"} {
		if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
			cfg.GitHubMirror = v
			break
		}
	}
	cfg.ModelBaseURL = strings.TrimSpace(os.Getenv("ASTRORDER_R2T2_MODEL_BASE"))
	cfg.RuntimeOverride = strings.TrimSpace(os.Getenv("ASTRORDER_R2T2_RUNTIME_URL"))

	return cfg
}

func isChinaMirrorSetting(mirror string) bool {
	switch strings.ToLower(strings.TrimSpace(mirror)) {
	case "cn", "china":
		return true
	default:
		return false
	}
}

func resolveModelURLs(cfg downloadNetworkConfig, filename string) []string {
	var candidates []string
	if base := strings.TrimRight(strings.TrimSpace(cfg.ModelBaseURL), "/"); base != "" {
		candidates = append(candidates, base+"/"+filename)
	}
	if ep := strings.TrimRight(strings.TrimSpace(cfg.HFEndpoint), "/"); ep != "" {
		candidates = append(candidates, ep+modelRepoSuffix+filename)
	}
	if isChinaMirrorSetting(cfg.Mirror) {
		candidates = append(candidates, DefaultCNHFMirror+modelRepoSuffix+filename)
	}
	candidates = append(candidates, ModelBase+filename)
	return dedupeURLs(candidates)
}

func platformRuntimeURL() string {
	if runtime.GOOS == "darwin" {
		if runtime.GOARCH == "arm64" {
			return DarwinArm64Runtime
		}
		return DarwinAmd64Runtime
	}
	return RuntimeURL
}

func resolveRuntimeURLs(cfg downloadNetworkConfig) []string {
	var candidates []string
	baseURL := platformRuntimeURL()
	if override := strings.TrimSpace(cfg.RuntimeOverride); override != "" {
		candidates = append(candidates, override)
	}
	if mirrored := applyGitHubMirror(baseURL, cfg.GitHubMirror); mirrored != "" {
		candidates = append(candidates, mirrored)
	}
	if isChinaMirrorSetting(cfg.Mirror) {
		candidates = append(candidates, DefaultCNGitHubProxy+"/"+baseURL)
	}
	candidates = append(candidates, baseURL)
	return dedupeURLs(candidates)
}

func applyGitHubMirror(rawURL, mirror string) string {
	m := strings.TrimSpace(mirror)
	if m == "" {
		return ""
	}
	if strings.Contains(m, "{url}") {
		return strings.ReplaceAll(m, "{url}", rawURL)
	}
	lower := strings.ToLower(m)
	if strings.HasSuffix(lower, "/https://") || strings.HasSuffix(lower, "/http://") {
		idx := strings.LastIndex(lower, "/http")
		return m[:idx+1] + rawURL
	}
	parsed, err := url.Parse(m)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ""
	}
	hostLower := strings.ToLower(parsed.Host)
	for _, prefixHint := range []string{"ghproxy", "gh-proxy", "ghfast", "ghp.ci", "gh.llkk.cc"} {
		if strings.Contains(hostLower, prefixHint) {
			return strings.TrimRight(m, "/") + "/" + rawURL
		}
	}
	const githubOrigin = "https://github.com"
	if strings.HasPrefix(rawURL, githubOrigin) {
		return strings.TrimRight(m, "/") + strings.TrimPrefix(rawURL, githubOrigin)
	}
	return strings.TrimRight(m, "/") + "/" + rawURL
}

func dedupeURLs(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, u := range in {
		trimmed := strings.TrimSpace(u)
		if trimmed == "" {
			continue
		}
		if _, dup := seen[trimmed]; dup {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

func (m *LocalR2T2Manager) buildDownloadClient(cfg downloadNetworkConfig) (*http.Client, error) {
	proxyFn := func(req *http.Request) (*url.URL, error) {
		if req == nil || req.URL == nil {
			return nil, nil
		}
		return httpproxy.FromEnvironment().ProxyFunc()(req.URL)
	}
	if cfg.ProxyURL != "" {
		parsedProxy, err := url.Parse(cfg.ProxyURL)
		if err != nil || parsedProxy.Scheme == "" || parsedProxy.Host == "" {
			return nil, fmt.Errorf("代理地址格式无效: %q", cfg.ProxyURL)
		}
		proxyFn = http.ProxyURL(parsedProxy)
	}

	if m.httpClient != nil {
		if m.httpClient.Transport == nil {
			cloned := http.DefaultTransport.(*http.Transport).Clone()
			cloned.Proxy = proxyFn
			cp := *m.httpClient
			cp.Transport = cloned
			return &cp, nil
		}
		if tr, ok := m.httpClient.Transport.(*http.Transport); ok {
			cloned := tr.Clone()
			cloned.Proxy = proxyFn
			cp := *m.httpClient
			cp.Transport = cloned
			return &cp, nil
		}
		return m.httpClient, nil
	}

	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 proxyFn,
			DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: 30 * time.Second,
			IdleConnTimeout:       90 * time.Second,
			ForceAttemptHTTP2:     true,
		},
	}, nil
}

func (m *LocalR2T2Manager) runtimeVersionMatches() bool {
	raw, err := os.ReadFile(filepath.Join(m.runtimeDir, runtimeVersionFile))
	return err == nil && strings.TrimSpace(string(raw)) == RuntimeVersion
}

func (m *LocalR2T2Manager) ensureResources(ctx context.Context) error {
	haveServer := fileExists(m.serverPath)
	needRuntime := !haveServer || !m.runtimeVersionMatches()
	needModel := !fileExists(m.modelPath)
	needMMProj := !fileExists(m.mmprojPath)
	if !needRuntime && !needModel && !needMMProj {
		return nil
	}

	m.mu.Lock()
	m.state = "installing"
	prog := 0.0
	m.progress = &prog
	m.mu.Unlock()

	_ = os.MkdirAll(m.runtimeDir, 0o755)
	_ = os.MkdirAll(m.modelDir, 0o755)

	netCfg := m.resolveDownloadNetworkConfig(ctx)
	dlClient, err := m.buildDownloadClient(netCfg)
	if err != nil {
		if haveServer && !needModel && !needMMProj {
			return nil
		}
		return err
	}

	type dlTask struct {
		urls      []string
		target    string
		isRuntime bool
	}
	var downloads []dlTask
	runtimeZip := filepath.Join(m.resourceDir, "llama-vulkan.zip")

	if needRuntime {
		downloads = append(downloads, dlTask{urls: resolveRuntimeURLs(netCfg), target: runtimeZip, isRuntime: true})
	}
	if needModel {
		downloads = append(downloads, dlTask{urls: resolveModelURLs(netCfg, ModelName), target: m.modelPath})
	}
	if needMMProj {
		downloads = append(downloads, dlTask{urls: resolveModelURLs(netCfg, MMProjName), target: m.mmprojPath})
	}

	total := len(downloads)
	runtimeDownloaded := false
	for i, t := range downloads {
		if err := m.downloadFileFromCandidates(ctx, dlClient, t.urls, t.target, i, total); err != nil {
			// Best-effort upgrade: if an older runtime binary is already usable, keep it when offline/unreachable.
			if t.isRuntime && haveServer {
				continue
			}
			return err
		}
		if t.isRuntime {
			runtimeDownloaded = true
		}
	}

	if runtimeDownloaded && fileExists(runtimeZip) {
		if err := m.installRuntimeArchive(runtimeZip, haveServer); err != nil && !haveServer {
			return err
		}
		_ = os.Remove(runtimeZip)
	}

	if !fileExists(m.serverPath) || !fileExists(m.modelPath) || !fileExists(m.mmprojPath) {
		return errors.New("本地语音插件资源不完整。")
	}

	return nil
}

func (m *LocalR2T2Manager) installRuntimeArchive(archivePath string, hasExisting bool) error {
	stageDir, err := os.MkdirTemp(m.resourceDir, "runtime-new-*")
	if err != nil {
		return fmt.Errorf("create runtime staging dir: %w", err)
	}
	defer os.RemoveAll(stageDir)

	if err := extractRuntimeArchive(archivePath, stageDir); err != nil {
		return fmt.Errorf("extract runtime: %w", err)
	}
	exeName := filepath.Base(m.serverPath)
	if !fileExists(filepath.Join(stageDir, exeName)) {
		return fmt.Errorf("extracted runtime missing %s", exeName)
	}
	if err := os.WriteFile(filepath.Join(stageDir, runtimeVersionFile), []byte(RuntimeVersion+"\n"), 0o644); err != nil {
		return fmt.Errorf("write runtime version marker: %w", err)
	}

	backupDir := filepath.Join(m.resourceDir, "runtime.prev")
	_ = os.RemoveAll(backupDir)
	movedOld := false
	if _, statErr := os.Stat(m.runtimeDir); statErr == nil {
		if err := os.Rename(m.runtimeDir, backupDir); err != nil {
			if hasExisting {
				return fmt.Errorf("swap existing runtime: %w", err)
			}
			// Fallback to in-place extraction on first install if empty dir could not be renamed.
			if err := extractRuntimeArchive(archivePath, m.runtimeDir); err != nil {
				return fmt.Errorf("extract runtime: %w", err)
			}
			_ = os.WriteFile(filepath.Join(m.runtimeDir, runtimeVersionFile), []byte(RuntimeVersion+"\n"), 0o644)
			return nil
		}
		movedOld = true
	}
	if err := os.Rename(stageDir, m.runtimeDir); err != nil {
		if movedOld {
			_ = os.Rename(backupDir, m.runtimeDir)
		}
		return fmt.Errorf("activate new runtime: %w", err)
	}
	if movedOld {
		_ = os.RemoveAll(backupDir)
	}
	return nil
}

func (m *LocalR2T2Manager) downloadFileFromCandidates(ctx context.Context, client *http.Client, urls []string, target string, index, total int) error {
	if len(urls) == 0 {
		return errors.New("未配置有效的下载地址。")
	}
	var lastErr error
	for _, candidate := range urls {
		if ctx.Err() != nil {
			return errors.New("安装已取消。")
		}
		err := m.downloadFile(ctx, client, candidate, target, index, total)
		if err == nil {
			return nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return errors.New("安装已取消。")
		}
	}
	return lastErr
}

func (m *LocalR2T2Manager) downloadFile(ctx context.Context, client *http.Client, targetURL, target string, index, total int) error {
	part := target + ".part"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Astrorder/0.1")

	if client == nil {
		client = m.httpClient
	}
	if client == nil {
		client = &http.Client{}
	}

	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return errors.New("安装已取消。")
		}
		return fmt.Errorf("download error (%s): %w", targetURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download status %d for %s", resp.StatusCode, targetURL)
	}

	out, err := os.Create(part)
	if err != nil {
		return err
	}
	completed := false
	defer func() {
		if !completed {
			_ = out.Close()
			_ = os.Remove(part)
		}
	}()

	contentLength := resp.ContentLength
	var received int64
	buf := make([]byte, 1024*1024)

	for {
		select {
		case <-ctx.Done():
			return errors.New("安装已取消。")
		default:
		}

		n, rErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := out.Write(buf[:n]); wErr != nil {
				return wErr
			}
			received += int64(n)
			var fraction float64
			if contentLength > 0 {
				fraction = float64(received) / float64(contentLength)
			}
			p := (float64(index) + fraction) / float64(total)
			m.mu.Lock()
			m.progress = &p
			m.mu.Unlock()
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			return rErr
		}
	}

	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Rename(part, target); err != nil {
		_ = os.Remove(part)
		return err
	}
	completed = true
	return nil
}

func extractRuntimeArchive(src, dest string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	var magic [2]byte
	n, _ := io.ReadFull(f, magic[:])
	_ = f.Close()
	if n == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		return untarGzFlattened(src, dest)
	}
	return unzip(src, dest)
}

func untarGzFlattened(src, dest string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()

	cleanDest := filepath.Clean(dest)
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		// llama.cpp macOS tarballs wrap binaries under a top-level folder (e.g. llama-b13146/).
		name := strings.TrimPrefix(filepath.ToSlash(hdr.Name), "./")
		parts := strings.Split(name, "/")
		if len(parts) > 1 && parts[0] != "" {
			name = strings.Join(parts[1:], "/")
		}
		if name == "" || name == "." {
			continue
		}
		fpath := filepath.Join(cleanDest, filepath.FromSlash(name))
		if !strings.HasPrefix(fpath, cleanDest+string(os.PathSeparator)) {
			return fmt.Errorf("illegal file path: %s", fpath)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(fpath, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(fpath), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(hdr.Mode) & 0o777
			if mode == 0 {
				mode = 0o644
			}
			outFile, err := os.OpenFile(fpath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(outFile, tr)
			closeErr := outFile.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
		case tar.TypeSymlink:
			if filepath.IsAbs(hdr.Linkname) {
				continue
			}
			linkTarget := filepath.Clean(filepath.Join(filepath.Dir(fpath), hdr.Linkname))
			if !strings.HasPrefix(linkTarget, cleanDest+string(os.PathSeparator)) {
				continue
			}
			_ = os.MkdirAll(filepath.Dir(fpath), 0o755)
			_ = os.Remove(fpath)
			if err := os.Symlink(hdr.Linkname, fpath); err != nil {
				return err
			}
		}
	}
	return nil
}

func unzip(src, dest string) error {
	r, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer r.Close()

	for _, f := range r.File {
		fpath := filepath.Join(dest, f.Name)
		if !strings.HasPrefix(fpath, filepath.Clean(dest)+string(os.PathSeparator)) {
			return fmt.Errorf("illegal file path: %s", fpath)
		}
		if f.FileInfo().IsDir() {
			_ = os.MkdirAll(fpath, os.ModePerm)
			continue
		}
		if err = os.MkdirAll(filepath.Dir(fpath), os.ModePerm); err != nil {
			return err
		}
		outFile, err := os.OpenFile(fpath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, f.Mode())
		if err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			outFile.Close()
			return err
		}
		_, err = io.Copy(outFile, rc)
		outFile.Close()
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func findFreePort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port, nil
}

// IsRunning reports whether the local R2T2 llama-server is currently running or enabled in idle-sleep standby.
func (m *LocalR2T2Manager) IsRunning() bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.state == "running" && (m.port > 0 || (m.enabled && m.sleeping))
}

// TranscribePCM converts raw 16kHz 16-bit mono PCM into WAV, calls llama.cpp server /v1/chat/completions, and removes <asr_text> prefix.
func (m *LocalR2T2Manager) TranscribePCM(ctx context.Context, pcm []byte) (string, error) {
	if len(pcm) == 0 {
		return "", nil
	}
	wavBytes := pcmToWav(pcm, 16000, 1, 2)
	return m.TranscribeAudio(ctx, wavBytes, "wav")
}

// TranscribeAudio sends encoded audio bytes (e.g. "wav" or "mp3") to the local R2T2 llama-server,
// transparently waking the process if it is in idle sleep.
func (m *LocalR2T2Manager) TranscribeAudio(ctx context.Context, audioBytes []byte, format string) (string, error) {
	releaseActivity := m.BeginActivity()
	defer releaseActivity()

	if err := m.EnsureRunning(ctx); err != nil {
		return "", err
	}

	m.mu.RLock()
	port := m.port
	m.mu.RUnlock()
	if port == 0 {
		return "", errors.New("R2T2 本地流式听写插件未运行。")
	}

	if len(audioBytes) == 0 {
		return "", nil
	}
	fmtName := strings.ToLower(strings.TrimSpace(format))
	if fmtName == "" {
		fmtName = "wav"
	}

	b64Audio := base64.StdEncoding.EncodeToString(audioBytes)

	payload := map[string]any{
		"model": ModelName,
		"messages": []map[string]any{
			{
				"role": "user",
				"content": []map[string]any{
					{"type": "text", "text": "language Chinese"},
					{"type": "input_audio", "input_audio": map[string]string{
						"data":   b64Audio,
						"format": fmtName,
					}},
				},
			},
		},
		"temperature":  0,
		"max_tokens":   512,
		"cache_prompt": false,
	}

	jsonBytes, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	targetURL := fmt.Sprintf("http://127.0.0.1:%d/v1/chat/completions", port)

	m.inferenceMu.Lock()
	defer m.inferenceMu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(jsonBytes))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")

	client := m.httpClient
	if client == nil {
		client = &http.Client{
			Timeout:   120 * time.Second,
			Transport: &http.Transport{Proxy: nil},
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("inference request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("inference upstream status: %d", resp.StatusCode)
	}

	var resObj struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&resObj); err != nil {
		return "", errors.New("本地语音模型返回了无效结果。")
	}
	if len(resObj.Choices) == 0 {
		return "", errors.New("本地语音模型返回了无效文本。")
	}

	text := resObj.Choices[0].Message.Content
	marker := "<asr_text>"
	if idx := strings.Index(text, marker); idx != -1 {
		text = text[idx+len(marker):]
	}

	return strings.TrimSpace(text), nil
}

func pcmToWav(pcm []byte, sampleRate int, numChannels int, bytesPerSample int) []byte {
	buf := new(bytes.Buffer)
	dataSize := uint32(len(pcm))
	chunkSize := 36 + dataSize
	byteRate := uint32(sampleRate * numChannels * bytesPerSample)
	blockAlign := uint16(numChannels * bytesPerSample)
	bitsPerSample := uint16(bytesPerSample * 8)

	buf.WriteString("RIFF")
	_ = binary.Write(buf, binary.LittleEndian, chunkSize)
	buf.WriteString("WAVEfmt ")
	_ = binary.Write(buf, binary.LittleEndian, uint32(16)) // Subchunk1Size (16 for PCM)
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))  // AudioFormat (1 for PCM)
	_ = binary.Write(buf, binary.LittleEndian, uint16(numChannels))
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(buf, binary.LittleEndian, byteRate)
	_ = binary.Write(buf, binary.LittleEndian, blockAlign)
	_ = binary.Write(buf, binary.LittleEndian, bitsPerSample)
	buf.WriteString("data")
	_ = binary.Write(buf, binary.LittleEndian, dataSize)
	buf.Write(pcm)

	return buf.Bytes()
}
