//go:build !js && !ios

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"astrorder.dev/mygo/internal/api"
)

const desktopFramework = "mygo"

// ShellInfo matches scripts/verify-local-release.mjs (assertDesktopCheckOutput)
// and desktop-wails ShellInfo JSON contract 1:1.
type ShellInfo struct {
	Framework         string `json:"framework"`
	Version           string `json:"version"`
	Commit            string `json:"commit,omitempty"`
	Platform          string `json:"platform"`
	Arch              string `json:"arch"`
	DesktopPID        int    `json:"desktopPid,omitempty"`
	Packaged          bool   `json:"packaged"`
	BackendConfigured bool   `json:"backendConfigured"`
	StateDir          string `json:"stateDir"`
	RootDir           string `json:"rootDir,omitempty"`
	KernelManagement  bool   `json:"kernelManagement"`
}

// DesktopConfig holds resolved paths and mode for the MyGo desktop executable.
type DesktopConfig struct {
	Backend  *url.URL
	StateDir string
	RootDir  string
	Packaged bool
}

type packagedBootstrapArgs struct {
	Packaged     bool
	Check        bool
	Backend      string
	APIURL       string
	Token        string
	StateDir     string
	Notification string
}

type packagedKernelController interface {
	Status(ctx context.Context) (map[string]any, error)
	Run(ctx context.Context, target, action string, confirmActive bool) (map[string]any, error)
	Login(ctx context.Context) (string, error)
}

type packagedSession struct {
	cfg DesktopConfig
	ctl *CtlClient
}

func resolvePackagedRootDir(exe string) string {
	exeDir := filepath.Dir(exe)
	// macOS bundle layout: Astrorder.app/Contents/MacOS/Astrorder -> Contents/Resources/server
	if runtime.GOOS == "darwin" ||
		(strings.EqualFold(filepath.Base(exeDir), "MacOS") &&
			strings.EqualFold(filepath.Base(filepath.Dir(exeDir)), "Contents")) {
		bundleServer := filepath.Join(filepath.Dir(exeDir), "Resources", "server")
		if info, err := os.Stat(bundleServer); err == nil && info.IsDir() {
			return bundleServer
		}
		if strings.EqualFold(filepath.Base(exeDir), "MacOS") {
			return bundleServer
		}
	}
	return filepath.Join(exeDir, "server")
}

func defaultStateBaseDir() (string, error) {
	if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
		return local, nil
	}
	if runtime.GOOS == "windows" {
		return "", fmt.Errorf("LOCALAPPDATA is required; pass --state-dir explicitly")
	}
	if cfgDir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		return cfgDir, nil
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		if runtime.GOOS == "darwin" {
			return filepath.Join(home, "Library", "Application Support"), nil
		}
		return filepath.Join(home, ".local", "share"), nil
	}
	return "", fmt.Errorf("state base directory is unavailable; pass --state-dir explicitly")
}

func loadDesktopConfig(backend, stateDir string, packaged bool) (DesktopConfig, error) {
	exe, exeErr := os.Executable()
	return loadDesktopConfigWithExe(backend, stateDir, packaged, exe, exeErr)
}

func loadDesktopConfigWithExe(backend, stateDir string, packaged bool, exe string, exeErr error) (DesktopConfig, error) {
	root, err := filepath.Abs("..")
	if err != nil {
		root = "."
	}
	if packaged && exeErr == nil && strings.TrimSpace(exe) != "" {
		root = resolvePackagedRootDir(exe)
	}

	baseDir, baseErr := defaultStateBaseDir()
	stateDir = strings.TrimSpace(stateDir)
	if stateDir == "" {
		if baseErr != nil {
			return DesktopConfig{}, baseErr
		}
		if packaged {
			stateDir = filepath.Join(baseDir, "Astrorder")
		} else {
			stateDir = filepath.Join(baseDir, "Astrorder-MyGo-Dev")
		}
	}
	absolute, err := filepath.Abs(stateDir)
	if err != nil {
		return DesktopConfig{}, err
	}
	if !packaged && baseDir != "" {
		production := filepath.Join(baseDir, "Astrorder")
		rel, relErr := filepath.Rel(production, absolute)
		if relErr == nil && (rel == "." || (!filepath.IsAbs(rel) && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))) {
			return DesktopConfig{}, fmt.Errorf("development shell must not use the production state directory")
		}
	}

	cfg := DesktopConfig{
		StateDir: absolute,
		RootDir:  root,
		Packaged: packaged,
	}

	backend = strings.TrimSpace(backend)
	if backend == "" {
		return cfg, nil
	}
	u, err := url.Parse(backend)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return DesktopConfig{}, fmt.Errorf("invalid backend URL %q", backend)
	}
	cfg.Backend = u
	return cfg, nil
}

// CtlClient invokes astrorderctl with hidden console windows on Windows.
type CtlClient struct {
	CtlPath  string
	RootDir  string
	StateDir string
}

func NewCtlClient(rootDir, stateDir string) (*CtlClient, error) {
	exe, _ := os.Executable()
	ctlPath := resolveCtlExecutable(exe, rootDir)
	if ctlPath == "" {
		return nil, errors.New("astrorderctl executable not found")
	}
	return &CtlClient{
		CtlPath:  ctlPath,
		RootDir:  rootDir,
		StateDir: stateDir,
	}, nil
}

func resolveCtlExecutable(currentExe, rootDir string) string {
	binName := "astrorderctl"
	if runtime.GOOS == "windows" {
		binName = "astrorderctl.exe"
	}
	candidates := []string{
		filepath.Join(rootDir, "bin", binName),
		filepath.Join(rootDir, "server", "bin", binName),
		filepath.Join(rootDir, "bin", "astrorderctl"),
		filepath.Join(rootDir, "bin", "astrorderctl.exe"),
		filepath.Join(rootDir, "app-server-go", "bin", binName),
	}
	if strings.TrimSpace(currentExe) != "" {
		exeDir := filepath.Dir(currentExe)
		prefix := []string{
			filepath.Join(exeDir, "server", "bin", binName),
			filepath.Join(exeDir, "..", "Resources", "server", "bin", binName),
			filepath.Join(exeDir, binName),
			filepath.Join(exeDir, "bin", binName),
			filepath.Join(filepath.Dir(exeDir), "bin", binName),
		}
		candidates = append(prefix, candidates...)
	}

	for _, c := range candidates {
		if strings.TrimSpace(c) == "" {
			continue
		}
		if fi, err := os.Stat(c); err == nil && !fi.IsDir() {
			return c
		}
	}
	return ""
}

func (c *CtlClient) invoke(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, c.CtlPath, args...)
	cmd.Dir = c.RootDir
	cmd.Stdin = nil
	cmd.Env = append(os.Environ(), "ASTRORDER_DESKTOP_PID="+strconv.Itoa(os.Getpid()))
	configureCtlCommand(cmd)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return nil, ctlInvocationError(args, stdout.Bytes(), stderr.Bytes(), err)
	}
	return stdout.Bytes(), nil
}

// invokeIndependent launches daemon updates detached from context cancellation so
// the CLI lifecycle broker can finish cleanly even if the desktop shell exits.
func (c *CtlClient) invokeIndependent(ctx context.Context, args ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(c.StateDir, 0o700); err != nil {
		return nil, err
	}
	output, err := os.CreateTemp(c.StateDir, "daemon-update-*.log")
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(c.CtlPath, args...)
	cmd.Dir = c.RootDir
	cmd.Stdin = nil
	cmd.Env = append(os.Environ(), "ASTRORDER_DESKTOP_PID="+strconv.Itoa(os.Getpid()))
	cmd.Stdout = output
	cmd.Stderr = output
	configureIndependentCtlCommand(cmd)
	if err := cmd.Start(); err != nil {
		output.Close()
		os.Remove(output.Name())
		return nil, fmt.Errorf("start independent update controller: %w", err)
	}
	output.Close()

	type outcome struct {
		body []byte
		err  error
	}
	finished := make(chan outcome, 1)
	go func() {
		waitErr := cmd.Wait()
		body, readErr := os.ReadFile(output.Name())
		if waitErr != nil {
			waitErr = ctlInvocationError(args, body, nil, waitErr)
		}
		finished <- outcome{body, errors.Join(waitErr, readErr)}
	}()

	select {
	case result := <-finished:
		return result.body, result.err
	case <-ctx.Done():
		return nil, fmt.Errorf("update controller continues independently; result log: %s: %w", output.Name(), ctx.Err())
	}
}

func ctlInvocationError(args []string, stdout, stderr []byte, cause error) error {
	var result struct {
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(stdout, &result) == nil {
		if result.Message != "" {
			return fmt.Errorf("%s: %w", result.Message, cause)
		}
		if result.Error != "" {
			return fmt.Errorf("%s: %w", result.Error, cause)
		}
	}
	return fmt.Errorf("invoke ctl %v failed: %w, stderr: %s", args, cause, strings.TrimSpace(string(stderr)))
}

// Status queries authoritative app and daemon service status via astrorderctl.
func (c *CtlClient) Status(ctx context.Context) (map[string]any, error) {
	res := make(map[string]any, 2)
	for _, target := range []string{"app", "daemon"} {
		out, err := c.invoke(ctx, "service", target, "status", "--root", c.RootDir, "--state-dir", c.StateDir)
		var parsed map[string]any
		if err == nil {
			err = json.Unmarshal(out, &parsed)
		}
		if err != nil {
			res[target] = map[string]any{"ok": false, "state": "unknown", "error": err.Error()}
			continue
		}
		res[target] = parsed
	}
	return res, nil
}

// Run executes an astrorderctl service lifecycle action for app or daemon.
func (c *CtlClient) Run(ctx context.Context, target, action string, confirmActive bool) (map[string]any, error) {
	if target != "app" && target != "daemon" {
		return nil, fmt.Errorf("invalid target: %s", target)
	}
	switch action {
	case "start", "stop", "restart", "install", "update", "update-check":
	default:
		return nil, fmt.Errorf("invalid action: %s", action)
	}
	if (action == "install" || action == "update" || action == "update-check") && target != "daemon" {
		return nil, fmt.Errorf("action %s is only valid for daemon", action)
	}

	args := []string{"service", target, action, "--root", c.RootDir, "--state-dir", c.StateDir}
	if confirmActive {
		args = append(args, "--confirm-active")
	}

	var out []byte
	var err error
	if target == "daemon" && action == "update" {
		out, err = c.invokeIndependent(ctx, args...)
	} else {
		out, err = c.invoke(ctx, args...)
		if err != nil && target == "app" && (action == "start" || action == "restart") &&
			strings.Contains(err.Error(), "configured App executable must be inside --root") {
			if _, provErr := c.Provision(ctx); provErr == nil {
				out, err = c.invoke(ctx, args...)
			}
		}
	}
	if err != nil {
		return nil, err
	}
	var parsed map[string]any
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil, fmt.Errorf("invalid json output from ctl: %w", err)
	}
	return parsed, nil
}

// Login obtains the current live access token from astrorderctl.
func (c *CtlClient) Login(ctx context.Context) (string, error) {
	out, err := c.invoke(ctx, "login", "--state-dir", c.StateDir)
	if err != nil {
		return "", err
	}
	return string(bytes.TrimSpace(out)), nil
}

func appServerExecutableName() string {
	if runtime.GOOS == "windows" {
		return "astrorder-app.exe"
	}
	return "astrorder-app"
}

// Provision ensures stateDir/production.json exists and returns the resolved local App origin.
func (c *CtlClient) Provision(ctx context.Context) (string, error) {
	_, err := c.invoke(
		ctx,
		"provision",
		"--root", c.RootDir,
		"--state-dir", c.StateDir,
		"--data-dir", filepath.Join(c.StateDir, "data"),
		"--app-executable", filepath.Join(c.RootDir, "bin", appServerExecutableName()),
		"--desktop-origin",
	)
	if err != nil {
		return "", err
	}
	return readProductionOrigin(c.StateDir)
}

func readProductionOrigin(stateDir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(stateDir, "production.json"))
	if err != nil {
		return "", err
	}
	var settings struct {
		Environment struct {
			Port json.RawMessage `json:"ASTRORDER_PORT"`
		} `json:"environment"`
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		return "", fmt.Errorf("invalid public desktop settings")
	}
	portText := strings.TrimSpace(string(settings.Environment.Port))
	if len(portText) > 0 && portText[0] == '"' {
		if err := json.Unmarshal(settings.Environment.Port, &portText); err != nil {
			return "", fmt.Errorf("invalid App port in desktop settings")
		}
	}
	port, err := strconv.Atoi(strings.TrimSpace(portText))
	if err != nil || port < 1 || port > 65535 {
		return "", fmt.Errorf("invalid App port in desktop settings")
	}
	return "http://127.0.0.1:" + strconv.Itoa(port), nil
}

// EnsureKernelsStarted verifies daemon and app are running, starting any that are stopped.
func (c *CtlClient) EnsureKernelsStarted(ctx context.Context) error {
	status, _ := c.Status(ctx)
	for _, target := range []string{"daemon", "app"} {
		if status != nil {
			if raw, ok := status[target].(map[string]any); ok {
				if raw["ok"] == true && raw["state"] == "running" {
					continue
				}
			}
		}
		res, err := c.Run(ctx, target, "start", false)
		if err != nil {
			return fmt.Errorf("%s start: %w", target, err)
		}
		if res["ok"] != true || res["state"] != "running" {
			return fmt.Errorf("%s did not reach running state", target)
		}
	}
	return nil
}

// FindClassicWailsExe locates a preserved classic Wails WebView desktop binary:
//  1. Sibling Astrorder-Wails.exe next to current executable
//  2. Sibling Astrorder-Legacy.exe next to current executable
//  3. Sibling under parent of rootDir (<installDir>/Astrorder-Wails.exe)
//  4. Workspace fallback desktop-wails/bin/Astrorder.exe
func FindClassicWailsExe(rootDir string) string {
	exe, _ := os.Executable()
	cwd, _ := os.Getwd()
	return findClassicWailsExeFrom(exe, rootDir, cwd)
}

func findClassicWailsExeFrom(currentExe, rootDir, cwd string) string {
	var candidates []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p != "" {
			candidates = append(candidates, p)
		}
	}

	if strings.TrimSpace(currentExe) != "" {
		exeDir := filepath.Dir(currentExe)
		add(filepath.Join(exeDir, "Astrorder-Wails.exe"))
		add(filepath.Join(exeDir, "Astrorder-Legacy.exe"))
		if runtime.GOOS != "windows" {
			add(filepath.Join(exeDir, "Astrorder-Wails"))
			add(filepath.Join(exeDir, "Astrorder-Legacy"))
		}
	}

	if strings.TrimSpace(rootDir) != "" {
		parent := filepath.Dir(rootDir)
		add(filepath.Join(parent, "Astrorder-Wails.exe"))
		add(filepath.Join(parent, "Astrorder-Legacy.exe"))
		add(filepath.Join(rootDir, "desktop-wails", "bin", "Astrorder.exe"))
		add(filepath.Join(parent, "desktop-wails", "bin", "Astrorder.exe"))
	}

	if strings.TrimSpace(cwd) != "" {
		add(filepath.Join(cwd, "desktop-wails", "bin", "Astrorder.exe"))
		add(filepath.Join(filepath.Dir(cwd), "desktop-wails", "bin", "Astrorder.exe"))
	}

	var currentInfo os.FileInfo
	if currentExe != "" {
		currentInfo, _ = os.Stat(currentExe)
	}
	currentAbs, _ := filepath.Abs(currentExe)

	seen := make(map[string]bool, len(candidates))
	for _, cand := range candidates {
		abs, err := filepath.Abs(cand)
		if err != nil {
			continue
		}
		key := strings.ToLower(abs)
		if seen[key] {
			continue
		}
		seen[key] = true

		fi, err := os.Stat(abs)
		if err != nil || fi.IsDir() {
			continue
		}
		if currentAbs != "" && strings.EqualFold(abs, currentAbs) {
			continue
		}
		if currentInfo != nil && os.SameFile(currentInfo, fi) {
			continue
		}
		return abs
	}
	return ""
}

func classicWailsLaunchArgs(exePath, stateDir string) []string {
	exeDir := filepath.Dir(exePath)
	var args []string
	if fi, err := os.Stat(filepath.Join(exeDir, "server")); err == nil && fi.IsDir() {
		args = append(args, "--packaged")
		if strings.TrimSpace(stateDir) != "" {
			args = append(args, "--state-dir", stateDir)
		}
	}
	return args
}

// LaunchClassicWails launches the preserved classic Wails WebView desktop edition detached.
func LaunchClassicWails(rootDir, stateDir string) error {
	exePath := FindClassicWailsExe(rootDir)
	if exePath == "" {
		return errors.New("未找到经典版 Wails 客户端（Astrorder-Wails.exe），请确认安装目录中保留了经典版程序")
	}
	args := classicWailsLaunchArgs(exePath, stateDir)
	cmd := exec.Command(exePath, args...)
	cmd.Dir = filepath.Dir(exePath)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	configureDetachedGUICommand(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 %s 失败: %w", filepath.Base(exePath), err)
	}
	return nil
}

func buildShellInfo(cfg DesktopConfig, ctl *CtlClient, explicitBackend bool) ShellInfo {
	return ShellInfo{
		Framework:         desktopFramework,
		Version:           appVersion,
		Commit:            appCommit,
		Platform:          runtime.GOOS,
		Arch:              runtime.GOARCH,
		DesktopPID:        os.Getpid(),
		Packaged:          cfg.Packaged,
		BackendConfigured: cfg.Backend != nil || explicitBackend,
		StateDir:          cfg.StateDir,
		RootDir:           cfg.RootDir,
		KernelManagement:  ctl != nil,
	}
}

func writeShellInfoJSON(w io.Writer, info ShellInfo) error {
	return json.NewEncoder(w).Encode(info)
}

func preparePackagedSession(args packagedBootstrapArgs) (*packagedSession, bool, error) {
	backendArg := strings.TrimSpace(args.Backend)
	if backendArg == "" {
		backendArg = strings.TrimSpace(args.APIURL)
	}
	cfg, err := loadDesktopConfig(backendArg, args.StateDir, args.Packaged)
	if err != nil {
		return nil, false, err
	}
	ctl, _ := NewCtlClient(cfg.RootDir, cfg.StateDir)

	if args.Check {
		info := buildShellInfo(cfg, ctl, backendArg != "")
		if err := writeShellInfoJSON(os.Stdout, info); err != nil {
			return nil, true, err
		}
		return nil, true, nil
	}

	return &packagedSession{
		cfg: cfg,
		ctl: ctl,
	}, false, nil
}

func (p *packagedSession) ApplyDiscovery(apiCfg *api.Config, args packagedBootstrapArgs) {
	if p == nil || apiCfg == nil {
		return
	}
	if p.cfg.Packaged && p.cfg.StateDir != "" {
		if origin, err := readProductionOrigin(p.cfg.StateDir); err == nil && origin != "" && args.APIURL == "" && args.Backend == "" {
			apiCfg.BaseURL = origin
		}
		apiCfg.StateDir = p.cfg.StateDir
	}
	if p.cfg.Backend != nil {
		apiCfg.BaseURL = strings.TrimRight(p.cfg.Backend.String(), "/")
	}
	if args.APIURL != "" {
		apiCfg.BaseURL = strings.TrimRight(strings.TrimSpace(args.APIURL), "/")
	}
	if args.Token != "" {
		apiCfg.Token = strings.TrimSpace(args.Token)
	}
}

func (p *packagedSession) AcquireSingleInstance(onSecondInstance func(args []string)) bool {
	if p == nil || !p.cfg.Packaged {
		return true
	}
	if !mygo.App.RequestSingleInstanceLock() {
		return false
	}
	if onSecondInstance != nil {
		mygo.App.OnSecondInstance(func(args []string, _ string) {
			onSecondInstance(args)
		})
	}
	return true
}

func (p *packagedSession) KernelController() packagedKernelController {
	if p == nil || p.ctl == nil {
		return nil
	}
	return p.ctl
}

func (p *packagedSession) ClassicWailsLauncher() func() error {
	rootDir := ""
	stateDir := ""
	if p != nil {
		rootDir = p.cfg.RootDir
		stateDir = p.cfg.StateDir
	}
	return func() error {
		return LaunchClassicWails(rootDir, stateDir)
	}
}

func (p *packagedSession) HasClassicWails() bool {
	rootDir := ""
	if p != nil {
		rootDir = p.cfg.RootDir
	}
	return FindClassicWailsExe(rootDir) != ""
}

// StartBackground boots/verifies app & daemon kernels in packaged mode without ever
// blocking the initial GUI paint, then refreshes endpoint credentials & tray status.
func (p *packagedSession) StartBackground(
	ctx context.Context,
	client *api.Client,
	onEndpointUpdated func(baseURL, token string),
	onTrayRefresh func(),
	onError func(msg string),
) {
	if p == nil || !p.cfg.Packaged || p.ctl == nil {
		return
	}
	go func() {
		bootCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()

		var liveURL string
		var provisionErr error
		if p.cfg.Backend != nil {
			liveURL = strings.TrimRight(p.cfg.Backend.String(), "/")
		}
		if provisioned, err := p.ctl.Provision(bootCtx); err == nil && provisioned != "" {
			if liveURL == "" {
				liveURL = provisioned
			}
		} else if err != nil {
			provisionErr = err
			log.Printf("astrorder-mygo: packaged provision warning: %v", err)
			if origin, readErr := readProductionOrigin(p.cfg.StateDir); readErr == nil && origin != "" && liveURL == "" {
				liveURL = origin
			}
		}

		if err := p.ctl.EnsureKernelsStarted(bootCtx); err != nil {
			log.Printf("astrorder-mygo: packaged kernel startup error: %v", err)
			if onError != nil {
				msg := "后台内核启动失败：" + err.Error()
				if provisionErr != nil {
					msg += "（配置同步失败：" + provisionErr.Error() + "）"
				}
				onError(msg)
			}
		}

		if onTrayRefresh != nil {
			onTrayRefresh()
		}

		liveToken, err := p.ctl.Login(bootCtx)
		if err != nil {
			log.Printf("astrorder-mygo: packaged ctl login warning: %v", err)
		}
		if liveURL == "" && p.cfg.StateDir != "" {
			if origin, readErr := readProductionOrigin(p.cfg.StateDir); readErr == nil && origin != "" {
				liveURL = origin
			}
		}
		if liveURL == "" || liveToken == "" {
			discovered := api.DiscoverConfig()
			if liveURL == "" {
				liveURL = discovered.BaseURL
			}
			if liveToken == "" {
				liveToken = discovered.Token
			}
		}

		if client != nil {
			curURL, curTok := client.Endpoint()
			if liveURL == "" {
				liveURL = curURL
			}
			if liveToken == "" {
				liveToken = curTok
			}
		}

		if onEndpointUpdated != nil && (liveURL != "" || liveToken != "") {
			onEndpointUpdated(liveURL, liveToken)
		}
	}()
}
