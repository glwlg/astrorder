package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Set only by the installer build; a development binary has no production defaults.
var defaultPackaged = "false"

func appServerExecutableName() string {
	if runtime.GOOS == "windows" {
		return "astrorder-app.exe"
	}
	return "astrorder-app"
}

func preparePackaged(cfg *Config, ctl *CtlClient) error {
	if !cfg.Packaged {
		return nil
	}
	if ctl == nil {
		return fmt.Errorf("astrorderctl executable is missing")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	_, err := ctl.invoke(ctx, "provision", "--root", cfg.RootDir, "--state-dir", cfg.StateDir, "--data-dir", filepath.Join(cfg.StateDir, "data"), "--app-executable", filepath.Join(cfg.RootDir, "bin", appServerExecutableName()), "--desktop-origin")
	if err != nil {
		return err
	}
	// Decode only the public port field; never return or log the envelope.
	raw, err := os.ReadFile(filepath.Join(cfg.StateDir, "production.json"))
	if err != nil {
		return err
	}
	var settings struct {
		Environment struct {
			Port json.RawMessage `json:"ASTRORDER_PORT"`
		} `json:"environment"`
	}
	if err = json.Unmarshal(raw, &settings); err != nil {
		return fmt.Errorf("invalid public desktop settings")
	}
	portText := string(settings.Environment.Port)
	if len(portText) > 0 && portText[0] == '"' {
		if err := json.Unmarshal(settings.Environment.Port, &portText); err != nil {
			return fmt.Errorf("invalid App port in desktop settings")
		}
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("invalid App port in desktop settings")
	}
	origin, _ := url.Parse("http://127.0.0.1:" + strconv.Itoa(port))
	if cfg.Backend != nil && cfg.Backend.Host != origin.Host {
		return fmt.Errorf("explicit backend does not match installed App settings")
	}
	cfg.Backend = origin
	return nil
}

func startKernels(ctx context.Context, run func(context.Context, string, string, bool) (map[string]any, error)) error {
	for _, target := range []string{"daemon", "app"} {
		result, err := run(ctx, target, "start", false)
		if err != nil {
			return fmt.Errorf("%s start: %w", target, err)
		}
		if result["ok"] != true || result["state"] != "running" {
			return fmt.Errorf("%s did not reach running state", target)
		}
	}
	return nil
}

func normalizeReleaseVersion(raw string) string {
	v := strings.TrimSpace(raw)
	v = strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V")
	return v
}

// ensureAppVersionCurrent restarts a stale already-running big kernel (astrorder-app)
// when its reported /health version differs from the newly launched packaged desktop
// shell (e.g., after macOS DMG drag-and-drop replacement). Never touches the small kernel.
func ensureAppVersionCurrent(ctx context.Context, backend *url.URL, expectedVersion string, run func(context.Context, string, string, bool) (map[string]any, error)) error {
	want := normalizeReleaseVersion(expectedVersion)
	if backend == nil || want == "" || want == "dev" || strings.HasSuffix(want, "-dev") {
		return nil
	}
	healthCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(healthCtx, http.MethodGet, strings.TrimRight(backend.String(), "/")+"/health", nil)
	if err != nil {
		return nil
	}
	client := &http.Client{
		Timeout:   3 * time.Second,
		Transport: &http.Transport{Proxy: nil},
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var payload struct {
		Version string `json:"version"`
	}
	if json.NewDecoder(resp.Body).Decode(&payload) != nil {
		return nil
	}
	running := normalizeReleaseVersion(payload.Version)
	if running == "" || running == want {
		return nil
	}
	log.Printf("desktop version %s differs from running app-server %s; restarting app-server", want, running)
	result, err := run(ctx, "app", "restart", false)
	if err != nil {
		return fmt.Errorf("app restart after upgrade (%s -> %s): %w", running, want, err)
	}
	if result["ok"] != true || result["state"] != "running" {
		return fmt.Errorf("app restart after upgrade (%s -> %s) did not reach running state", running, want)
	}
	return nil
}

func (s *ShellService) showError(title string, err error) {
	if err == nil {
		return
	}
	dlg := s.app.Dialog.Error().SetTitle(title).SetMessage(err.Error())
	if runtime.GOOS != "darwin" && s.window != nil {
		dlg.AttachToWindow(s.window)
	}
	dlg.Show()
}
func (s *ShellService) exitClient() {
	if !s.opMu.TryLock() {
		s.showError("无法退出星序", fmt.Errorf("另一个服务操作正在执行"))
		return
	}
	defer s.opMu.Unlock()
	decision := s.exitDecision()
	if decision.StopAppKernel {
		stopFn := s.stopAppKernelFn
		if stopFn == nil && s.ctl != nil {
			stopFn = func(ctx context.Context) (map[string]any, error) {
				return s.ctl.Run(ctx, "app", "stop", false)
			}
		}
		if stopFn != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			result, err := stopFn(ctx)
			cancel()
			if err != nil {
				log.Printf("warning: failed to stop app-server on client exit: %v", err)
			} else if result["ok"] != true {
				log.Printf("warning: app-server stop returned non-ok on client exit: %v", result)
			}
		}
	} else {
		log.Printf("preserving shared app-server on Wails client exit (%s)", decision.Reason)
	}
	if s.preview != nil {
		s.preview.close()
	}
	if s.quit != nil {
		s.quit()
	}
}
