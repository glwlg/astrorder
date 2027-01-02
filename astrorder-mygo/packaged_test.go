//go:build !js && !ios

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/perf"
	"astrorder.dev/mygo/internal/shell"
	"astrorder.dev/mygo/internal/state"
)

func TestParseLaunchArgsDefaultsAndExplicitOverrides(t *testing.T) {
	// 1. Dev default: tray and hotkeys remain opt-in (false).
	opts, err := parseLaunchArgs(nil, false, io.Discard)
	if err != nil {
		t.Fatalf("dev default parse failed: %v", err)
	}
	if opts.Packaged || opts.EnableTray || opts.EnableHotkeys {
		t.Fatalf("dev defaults expected Packaged=false EnableTray=false EnableHotkeys=false, got %+v", opts)
	}

	// 2. Packaged default (via ldflags): tray and hotkeys automatically default to true.
	opts, err = parseLaunchArgs(nil, true, io.Discard)
	if err != nil {
		t.Fatalf("packaged default parse failed: %v", err)
	}
	if !opts.Packaged || !opts.EnableTray || !opts.EnableHotkeys {
		t.Fatalf("packaged defaults expected Packaged=true EnableTray=true EnableHotkeys=true, got %+v", opts)
	}

	// 3. CLI --packaged enables tray and hotkeys automatically even when ldflags default is false.
	opts, err = parseLaunchArgs([]string{"--packaged"}, false, io.Discard)
	if err != nil {
		t.Fatalf("--packaged parse failed: %v", err)
	}
	if !opts.Packaged || !opts.EnableTray || !opts.EnableHotkeys {
		t.Fatalf("--packaged expected tray & hotkeys true, got %+v", opts)
	}

	// 4. Explicit -tray=false / -hotkeys=false override packaged auto-enable.
	opts, err = parseLaunchArgs([]string{"--packaged", "-tray=false", "-hotkeys=false"}, true, io.Discard)
	if err != nil {
		t.Fatalf("explicit false override failed: %v", err)
	}
	if !opts.Packaged || opts.EnableTray || opts.EnableHotkeys {
		t.Fatalf("explicit -tray=false -hotkeys=false must be respected, got %+v", opts)
	}

	// 5. Dev binary with explicit -tray -hotkeys enables both while keeping Packaged=false.
	opts, err = parseLaunchArgs([]string{"-tray", "-hotkeys", "--perf", "--check", "--state-dir", "/tmp/st", "--backend", "http://127.0.0.1:30102", "--notification", "astrorder://n/1", "--api", "http://127.0.0.1:30102/", "--token", "tok-1"}, false, io.Discard)
	if err != nil {
		t.Fatalf("full flag parse failed: %v", err)
	}
	if opts.Packaged || !opts.EnableTray || !opts.EnableHotkeys || !opts.PerfHUD || !opts.Check {
		t.Fatalf("unexpected bool flags: %+v", opts)
	}
	if opts.StateDir != "/tmp/st" || opts.Backend != "http://127.0.0.1:30102" || opts.Notification != "astrorder://n/1" || opts.APIURL != "http://127.0.0.1:30102" || opts.Token != "tok-1" {
		t.Fatalf("unexpected string flags: %+v", opts)
	}
}

func TestLoadDesktopConfigLayoutsAndDevGuard(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("LOCALAPPDATA", tmp)

	// Packaged standard Windows/Linux layout: <install>/Astrorder.exe -> <install>/server
	installDir := filepath.Join(tmp, "Install")
	exePath := filepath.Join(installDir, "Astrorder.exe")
	cfg, err := loadDesktopConfigWithExe("", "", true, exePath, nil)
	if err != nil {
		t.Fatalf("packaged loadDesktopConfig failed: %v", err)
	}
	if !cfg.Packaged {
		t.Fatalf("expected Packaged=true")
	}
	wantRoot := filepath.Join(installDir, "server")
	if cfg.RootDir != wantRoot {
		t.Fatalf("RootDir = %q, want %q", cfg.RootDir, wantRoot)
	}
	wantState := filepath.Join(tmp, "Astrorder")
	if cfg.StateDir != wantState {
		t.Fatalf("StateDir = %q, want %q", cfg.StateDir, wantState)
	}

	// macOS bundle layout: Astrorder.app/Contents/MacOS/Astrorder -> Contents/Resources/server
	macExe := filepath.Join(tmp, "Astrorder.app", "Contents", "MacOS", "Astrorder")
	macRoot := resolvePackagedRootDir(macExe)
	wantMacRoot := filepath.Join(tmp, "Astrorder.app", "Contents", "Resources", "server")
	if macRoot != wantMacRoot {
		t.Fatalf("macOS resolvePackagedRootDir = %q, want %q", macRoot, wantMacRoot)
	}

	// Dev mode defaults to Astrorder-MyGo-Dev and rejects production Astrorder dir.
	devCfg, err := loadDesktopConfigWithExe("", "", false, exePath, nil)
	if err != nil {
		t.Fatalf("dev loadDesktopConfig failed: %v", err)
	}
	if !strings.HasSuffix(devCfg.StateDir, "Astrorder-MyGo-Dev") {
		t.Fatalf("dev StateDir = %q, want suffix Astrorder-MyGo-Dev", devCfg.StateDir)
	}
	if _, err := loadDesktopConfigWithExe("", filepath.Join(tmp, "Astrorder"), false, exePath, nil); err == nil {
		t.Fatalf("dev mode must refuse production state directory")
	}
}

func TestShellInfoCheckJSONContract(t *testing.T) {
	tmp := t.TempDir()
	installDir := filepath.Join(tmp, "AstrorderInstall")
	serverBin := filepath.Join(installDir, "server", "bin")
	if err := os.MkdirAll(serverBin, 0o755); err != nil {
		t.Fatal(err)
	}
	ctlName := "astrorderctl"
	if runtime.GOOS == "windows" {
		ctlName = "astrorderctl.exe"
	}
	ctlPath := filepath.Join(serverBin, ctlName)
	if err := os.WriteFile(ctlPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	cfg := DesktopConfig{
		RootDir:  filepath.Join(installDir, "server"),
		StateDir: filepath.Join(tmp, "Astrorder"),
		Packaged: true,
	}
	ctl, err := NewCtlClient(cfg.RootDir, cfg.StateDir)
	if err != nil {
		t.Fatalf("NewCtlClient failed: %v", err)
	}

	info := buildShellInfo(cfg, ctl, false)
	var buf bytes.Buffer
	if err := writeShellInfoJSON(&buf, info); err != nil {
		t.Fatalf("writeShellInfoJSON failed: %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("unmarshal check JSON: %v", err)
	}
	if decoded["framework"] != "mygo" {
		t.Fatalf("framework = %v, want mygo", decoded["framework"])
	}
	if decoded["packaged"] != true {
		t.Fatalf("packaged = %v, want true", decoded["packaged"])
	}
	if decoded["kernelManagement"] != true {
		t.Fatalf("kernelManagement = %v, want true", decoded["kernelManagement"])
	}
	if decoded["stateDir"] != cfg.StateDir || decoded["rootDir"] != cfg.RootDir {
		t.Fatalf("unexpected dirs in ShellInfo: %+v", decoded)
	}
	for _, field := range []string{"version", "platform", "arch", "desktopPid", "backendConfigured"} {
		if _, ok := decoded[field]; !ok {
			t.Fatalf("ShellInfo JSON missing required field %q: %s", field, buf.String())
		}
	}
}

func TestFindClassicWailsExePriorityAndArgs(t *testing.T) {
	tmp := t.TempDir()
	installDir := filepath.Join(tmp, "install")
	serverDir := filepath.Join(installDir, "server")
	repoDir := filepath.Join(tmp, "repo")
	wailsBinDir := filepath.Join(repoDir, "desktop-wails", "bin")
	for _, d := range []string{serverDir, wailsBinDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	currentExe := filepath.Join(installDir, "Astrorder.exe")
	if err := os.WriteFile(currentExe, []byte("mygo"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Fallback to repo desktop-wails/bin/Astrorder.exe when siblings are absent.
	repoWails := filepath.Join(wailsBinDir, "Astrorder.exe")
	if err := os.WriteFile(repoWails, []byte("wails-repo"), 0o755); err != nil {
		t.Fatal(err)
	}
	found := findClassicWailsExeFrom(currentExe, serverDir, repoDir)
	if found != repoWails {
		t.Fatalf("fallback found = %q, want %q", found, repoWails)
	}
	if args := classicWailsLaunchArgs(repoWails, ""); len(args) != 0 {
		t.Fatalf("repo fallback without server/ should not force --packaged, got %v", args)
	}

	// Sibling Astrorder-Legacy.exe beats repo fallback.
	legacyExe := filepath.Join(installDir, "Astrorder-Legacy.exe")
	if err := os.WriteFile(legacyExe, []byte("wails-legacy"), 0o755); err != nil {
		t.Fatal(err)
	}
	found = findClassicWailsExeFrom(currentExe, serverDir, repoDir)
	if found != legacyExe {
		t.Fatalf("legacy found = %q, want %q", found, legacyExe)
	}

	// Sibling Astrorder-Wails.exe has highest priority and passes --packaged because server/ exists.
	wailsExe := filepath.Join(installDir, "Astrorder-Wails.exe")
	if err := os.WriteFile(wailsExe, []byte("wails-primary"), 0o755); err != nil {
		t.Fatal(err)
	}
	found = findClassicWailsExeFrom(currentExe, serverDir, repoDir)
	if found != wailsExe {
		t.Fatalf("primary classic found = %q, want %q", found, wailsExe)
	}
	args := classicWailsLaunchArgs(wailsExe, filepath.Join(tmp, "state"))
	if len(args) < 1 || args[0] != "--packaged" {
		t.Fatalf("packaged sibling launch args = %v, want --packaged first", args)
	}

	// Never launches itself even if currentExe happens to be named Astrorder-Wails.exe.
	selfOnlyDir := filepath.Join(tmp, "self-only")
	if err := os.MkdirAll(selfOnlyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	selfWails := filepath.Join(selfOnlyDir, "Astrorder-Wails.exe")
	if err := os.WriteFile(selfWails, []byte("self"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := findClassicWailsExeFrom(selfWails, filepath.Join(selfOnlyDir, "server"), selfOnlyDir); got != "" {
		t.Fatalf("must never resolve currentExe itself, got %q", got)
	}
}

func TestCtlClientMockStatusStartAndLogin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script mock ctl test runs on Unix")
	}
	tmp := t.TempDir()
	rootDir := filepath.Join(tmp, "server")
	binDir := filepath.Join(rootDir, "bin")
	stateDir := filepath.Join(tmp, "state")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	logFile := filepath.Join(tmp, "ctl.log")
	mockCtl := filepath.Join(binDir, "astrorderctl")
	script := `#!/bin/sh
echo "$@" >> "` + logFile + `"
if [ "$1" = "login" ]; then
  echo "mock-live-token-123"
  exit 0
fi
if [ "$1" = "service" ] && [ "$2" = "daemon" ] && [ "$3" = "status" ]; then
  echo '{"ok":true,"state":"running","port":30002}'
  exit 0
fi
if [ "$1" = "service" ] && [ "$2" = "app" ] && [ "$3" = "status" ]; then
  echo '{"ok":true,"state":"stopped"}'
  exit 0
fi
if [ "$1" = "service" ] && [ "$2" = "app" ] && [ "$3" = "start" ]; then
  echo '{"ok":true,"state":"running","port":30001}'
  exit 0
fi
echo '{"ok":true,"state":"running"}'
`
	if err := os.WriteFile(mockCtl, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	ctl := &CtlClient{CtlPath: mockCtl, RootDir: rootDir, StateDir: stateDir}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := ctl.EnsureKernelsStarted(ctx); err != nil {
		t.Fatalf("EnsureKernelsStarted failed: %v", err)
	}
	tok, err := ctl.Login(ctx)
	if err != nil || tok != "mock-live-token-123" {
		t.Fatalf("Login = (%q, %v), want (mock-live-token-123, nil)", tok, err)
	}

	rawLog, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	calls := string(rawLog)
	if strings.Contains(calls, "service daemon start") {
		t.Fatalf("daemon was already running and should not have been started again:\n%s", calls)
	}
	if !strings.Contains(calls, "service app start") {
		t.Fatalf("stopped app kernel should have been started:\n%s", calls)
	}
}

func TestCtlClientRunRetriesAfterProvisionOnStaleRootError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script mock ctl test runs on Unix")
	}
	tmp := t.TempDir()
	rootDir := filepath.Join(tmp, "server")
	binDir := filepath.Join(rootDir, "bin")
	stateDir := filepath.Join(tmp, "state")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	prodJSON := filepath.Join(stateDir, "production.json")
	if err := os.WriteFile(prodJSON, []byte(`{"environment":{"ASTRORDER_PORT":"30001"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(tmp, "provisioned.flag")
	logFile := filepath.Join(tmp, "ctl.log")
	mockCtl := filepath.Join(binDir, "astrorderctl")
	script := `#!/bin/sh
echo "$@" >> "` + logFile + `"
if [ "$1" = "provision" ]; then
  touch "` + marker + `"
  echo '{"ok":true}'
  exit 0
fi
if [ "$1" = "service" ] && [ "$2" = "app" ] && [ "$3" = "start" ]; then
  if [ ! -f "` + marker + `" ]; then
    echo '{"ok":false,"error":"configured App executable must be inside --root (configured=\"/old/astrorder-app\", root=\"` + rootDir + `\")"}'
    exit 1
  fi
  echo '{"ok":true,"state":"running","port":30001}'
  exit 0
fi
echo '{"ok":true,"state":"running"}'
`
	if err := os.WriteFile(mockCtl, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	ctl := &CtlClient{CtlPath: mockCtl, RootDir: rootDir, StateDir: stateDir}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	res, err := ctl.Run(ctx, "app", "start", false)
	if err != nil {
		t.Fatalf("expected Run to self-heal via provision and retry, got error: %v", err)
	}
	if res["ok"] != true || res["state"] != "running" {
		t.Fatalf("unexpected healed Run result: %+v", res)
	}
	rawLog, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	calls := string(rawLog)
	if !strings.Contains(calls, "provision --root "+rootDir) {
		t.Fatalf("expected provision call during stale-root recovery, got:\n%s", calls)
	}
	if strings.Count(calls, "service app start") != 2 {
		t.Fatalf("expected exactly 2 app start calls (fail + retry), got:\n%s", calls)
	}
}

func TestQuickCommandHUDClassicWailsAndStartupBotOfficeHydration(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/bootstrap":
			_ = json.NewEncoder(w).Encode(api.BootstrapPayload{
				Cursor: 9,
				Agents: []api.Agent{{ID: "ag-local", Kind: "antigravity", Name: "本机 AGY"}},
				Projects: []api.Project{
					{ID: "proj-office-1", ProjectID: "proj-office-1", AgentID: "ag-local", ProjectName: "季度经营复盘", Workspace: `C:\Users\luwei\Office\Q4-Review`},
				},
				Sessions: []api.Session{
					{ID: "s-1", AgentID: "ag-local", Title: "Q4 复盘材料整理", ProjectID: "proj-office-1", ProjectName: "季度经营复盘", Workspace: `C:\Users\luwei\Office\Q4-Review`},
				},
			})
		case "/api/v1/bots":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.BotSummary{
					{ID: "bot-ops", Slug: "sre-guard", Name: "SRE 巡检机器人", Description: "7x24 值守", Workspace: "/srv/ops", OfficeMode: true},
				},
			})
		case "/api/v1/plugins/settings":
			_ = json.NewEncoder(w).Encode(api.PluginSettingsView{
				Enabled: map[string]bool{"workspace-noosphere": true},
				Configs: map[string]map[string]any{
					"office-workspace-mode": {
						"projects": map[string]any{
							"keys":       []string{"project:connection:local\x00proj-office-1"},
							"workspaces": []string{`\\?\C:\Users\luwei\Office\Q4-Review\`},
						},
					},
				},
			})
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	wb := shell.NewWorkbench(st, client, perf.NewCollector(32))
	defer wb.Stop()

	var launched atomic.Int32
	wb.SetClassicWailsLauncher(func() error {
		launched.Add(1)
		return nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wb.Start(ctx)

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		var ok bool
		st.Read(func(s *state.State) {
			ok = len(s.Bots) == 1 &&
				s.OfficeProjectKeys["project:connection:local\x00proj-office-1"] &&
				s.OfficeProjectWorkspaces["c:/users/luwei/office/q4-review"]
		})
		if ok {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	st.Read(func(s *state.State) {
		if len(s.Bots) != 1 || s.Bots[0].ID != "bot-ops" {
			t.Fatalf("expected startup Bots hydration, got %+v", s.Bots)
		}
		if !s.OfficeProjectKeys["project:connection:local\x00proj-office-1"] {
			t.Fatalf("expected startup OfficeProjectKeys hydrated, got %+v", s.OfficeProjectKeys)
		}
		if !s.OfficeProjectWorkspaces["c:/users/luwei/office/q4-review"] {
			t.Fatalf("expected startup OfficeProjectWorkspaces hydrated, got %+v", s.OfficeProjectWorkspaces)
		}
	})

	ui.TakeTurn(t)
	tt := ui.NewTester(wb.View, 1440, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Open 快捷指挥 via Alt+Space and verify branding, Classic Wails action, Noosphere 5 spaces, and hydrated Bot/Project.
	tt.Key(ui.Alt, ui.KeySpace)
	tt.Frame()
	if !wb.QuickHUDOpen() {
		t.Fatalf("Alt+Space did not open 快捷指挥")
	}
	for _, want := range []string{"快捷指挥", "打开经典版（Wails WebView）", "识海 · 总览", "识海 · 分身", "识海 · 推演", "识海 · 脉络", "识海 · 准则"} {
		if !tt.HasText(want) {
			t.Fatalf("快捷指挥 missing expected text %q", want)
		}
	}

	// Click classic Wails action and verify launcher + toast feedback.
	if err := tt.Click("打开经典版（Wails WebView）"); err != nil {
		t.Fatalf("click 打开经典版（Wails WebView）: %v", err)
	}
	tt.Frame()
	if launched.Load() != 1 {
		t.Fatalf("expected classic Wails launcher called once, got %d", launched.Load())
	}

	// Verify failure toast path too.
	wb.SetClassicWailsLauncher(func() error {
		return errors.New("binary missing")
	})
	if err := wb.LaunchClassicWails(); err == nil {
		t.Fatalf("expected error from failing classic Wails launcher")
	}
	var toastCount int
	st.Read(func(s *state.State) { toastCount = len(s.Toasts) })
	if toastCount == 0 {
		t.Fatalf("expected toast feedback on classic Wails launch")
	}

	// Verify per-window toast scoping (#135): a Settings-window toast must NOT render in main Workbench.
	wb.Navigate(state.RouteMeetings, "")
	st.PushWindowToast(state.ToastWindowSettings, "SETTINGS_ONLY_TOAST_SENTINEL", state.ToastSuccess, 5*time.Second)
	st.PushWindowToast(state.ToastWindowMain, "MAIN_WINDOW_TOAST_SENTINEL", state.ToastInfo, 5*time.Second)
	tt.Frame()
	if tt.HasText("SETTINGS_ONLY_TOAST_SENTINEL") {
		t.Fatalf("Settings-window toast leaked into main Workbench")
	}
	if !tt.HasText("MAIN_WINDOW_TOAST_SENTINEL") {
		t.Fatalf("expected main-window toast to render in main Workbench")
	}

	// Verify Cmd/Ctrl+R triggers RefreshWindow and pushes main-window toast (#139).
	tt.Key(ui.Cmd, ui.KeyR)
	tt.Frame()
	if !tt.HasText("已刷新当前窗口") {
		t.Fatalf("expected Ctrl+R/Cmd+R to trigger RefreshWindow toast")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned signal writes outside handlers: %v", ow)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}
