package toolchain

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/llmcompat"
	"astrorder.dev/app-server/internal/store"
)

type fakeOnboardingInjector struct {
	called    bool
	envID     string
	agentID   string
	agentKind string
}

func (f *fakeOnboardingInjector) InjectForOnboarding(_ context.Context, envID, agentID, agentKind string) (bool, []string, []string) {
	f.called = true
	f.envID = envID
	f.agentID = agentID
	f.agentKind = agentKind
	return true, []string{"astrorder-sessions", "astrorder-workspace"}, nil
}

func TestConfigureOnboardingSkipKeyAndAgentLLM(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)

	codexDir := filepath.Join(tmp, ".codex")
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	existingAuth := `{"tokens":{"access_token":"keep-oauth-token"}}`
	if err := os.WriteFile(filepath.Join(codexDir, "auth.json"), []byte(existingAuth), 0o600); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(filepath.Join(tmp, "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	injector := &fakeOnboardingInjector{}
	svc := NewService(Options{
		Store:              st,
		StateDir:           filepath.Join(tmp, "state"),
		DefaultWorkspace:   filepath.Join(tmp, "AstrorderWorkspace"),
		OnboardingInjector: injector,
	})
	defer svc.Close(context.Background())

	res, err := svc.ConfigureOnboarding(context.Background(), OnboardingConfigureRequest{
		EnvironmentID:      "local",
		AgentKind:          "codex",
		AgentID:            "codex-local",
		Model:              "gpt-5.4",
		SkipKey:            true,
		InjectCapabilities: true,
	})
	if err != nil {
		t.Fatalf("ConfigureOnboarding skip_key failed: %v", err)
	}
	if !res.OK || res.CredentialsWritten {
		t.Fatalf("expected ok=true credentials_written=false, got %+v", res)
	}
	if res.UniversalLLMMode != "agent" {
		t.Fatalf("expected universal_llm_mode=agent, got %+v", res)
	}
	if !res.CLIReady || len(res.InjectedSkills) != 2 || !injector.called {
		t.Fatalf("expected capabilities injected, got res=%+v injector=%+v", res, injector)
	}
	// Existing OAuth auth.json must remain untouched
	rawAuth, err := os.ReadFile(filepath.Join(codexDir, "auth.json"))
	if err != nil || string(rawAuth) != existingAuth {
		t.Fatalf("auth.json should not be overwritten when skip_key=true: %q err=%v", string(rawAuth), err)
	}
	// Default universal LLM should be configured with protocol=agent
	resolved := aiprovider.ResolveDefault(context.Background(), st)
	if !resolved.IsConfigured() || resolved.Protocol != llmcompat.ProtocolAgent || resolved.AgentID != "codex-local" || resolved.Model != "gpt-5.4" {
		t.Fatalf("unexpected resolved universal LLM: %+v", resolved)
	}
}

func TestConfigureOnboardingWithAPIKeyWritesCodexConfig(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)

	st, err := store.Open(filepath.Join(tmp, "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := NewService(Options{
		Store:            st,
		StateDir:         filepath.Join(tmp, "state"),
		DefaultWorkspace: filepath.Join(tmp, "AstrorderWorkspace"),
	})
	defer svc.Close(context.Background())

	res, err := svc.ConfigureOnboarding(context.Background(), OnboardingConfigureRequest{
		EnvironmentID: "local",
		AgentKind:     "codex",
		AgentID:       "codex-local",
		APIKey:        "sk-custom-onboarding-key",
		BaseURL:       "https://api.deepseek.com/v1",
		ProviderName:  "DeepSeek",
		Model:         "deepseek-chat",
		SkipKey:       false,
	})
	if err != nil {
		t.Fatalf("ConfigureOnboarding with key failed: %v", err)
	}
	if !res.OK || !res.CredentialsWritten || res.UniversalLLMMode != "api_key" {
		t.Fatalf("unexpected result: %+v", res)
	}

	rawAuth, err := os.ReadFile(filepath.Join(tmp, ".codex", "auth.json"))
	if err != nil {
		t.Fatalf("read auth.json: %v", err)
	}
	var authDoc map[string]any
	if err := json.Unmarshal(rawAuth, &authDoc); err != nil || authDoc["OPENAI_API_KEY"] != "sk-custom-onboarding-key" {
		t.Fatalf("unexpected auth.json: %s", string(rawAuth))
	}

	rawCfg, err := os.ReadFile(filepath.Join(tmp, ".codex", "config.toml"))
	if err != nil {
		t.Fatalf("read config.toml: %v", err)
	}
	cfgText := string(rawCfg)
	if !strings.Contains(cfgText, "https://api.deepseek.com/v1") || !strings.Contains(cfgText, `model = "deepseek-chat"`) {
		t.Fatalf("unexpected config.toml:\n%s", cfgText)
	}

	resolved := aiprovider.ResolveDefault(context.Background(), st)
	if !resolved.IsConfigured() || resolved.Protocol != llmcompat.ProtocolOpenAI || resolved.BaseURL != "https://api.deepseek.com/v1" || resolved.APIKey != "sk-custom-onboarding-key" {
		t.Fatalf("unexpected resolved LLM: %+v", resolved)
	}
}

func TestInspectRejectsBrokenPartialCodexBinary(t *testing.T) {
	tmp := t.TempDir()
	runtimesRoot := filepath.Join(tmp, "runtimes")
	npmGlobal := filepath.Join(runtimesRoot, "npm-global")
	if err := os.MkdirAll(npmGlobal, 0o755); err != nil {
		t.Fatal(err)
	}
	// Simulate a half-installed codex shim that exits 1 with an error on stderr.
	brokenBin := filepath.Join(npmGlobal, "codex")
	if err := os.WriteFile(brokenBin, []byte("#!/bin/sh\necho \"Error: Cannot find module '@openai/codex-linux'\" >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ASTRORDER_RUNTIMES_DIR", runtimesRoot)
	t.Setenv("PATH", npmGlobal)

	svc := NewService(Options{DataDir: tmp, StateDir: tmp})
	defer svc.Close(context.Background())

	val, err := svc.ValidateExecutable(context.Background(), "local", "codex", brokenBin)
	if err != nil {
		t.Fatalf("ValidateExecutable error: %v", err)
	}
	if val.Valid {
		t.Fatalf("broken non-zero binary must NOT validate as Valid: %+v", val)
	}
	if !strings.Contains(val.Error, "Cannot find module") {
		t.Fatalf("expected stderr reason in validation error, got %+v", val)
	}

	report, err := svc.Inspect(context.Background(), "local")
	if err != nil {
		t.Fatalf("Inspect error: %v", err)
	}
	var codexStatus *ToolStatus
	for i := range report.Items {
		if report.Items[i].ID == "codex" {
			codexStatus = &report.Items[i]
			break
		}
	}
	if codexStatus == nil {
		t.Fatalf("codex missing from report")
	}
	if codexStatus.Installed || codexStatus.Readiness != "broken" {
		t.Fatalf("expected broken codex to report Installed=false Readiness=broken, got %+v", codexStatus)
	}
	if LocalInstalledProbeWithDirs(context.Background(), tmp, tmp)("codex") {
		t.Fatalf("LocalInstalledProbeWithDirs must return false for broken codex binary")
	}
}

func TestConfigureOnboardingEnablesPluginAutoConnectsAndWiresAgent(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)

	st, err := store.Open(filepath.Join(tmp, "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	// Simulate fresh PC first boot before Codex was installed: agent-codex persisted as false.
	if err := st.SetAgentPluginEnabled(context.Background(), "codex", false); err != nil {
		t.Fatalf("disable agent-codex: %v", err)
	}

	injector := &fakeOnboardingInjector{}
	connectedKind := ""
	svc := NewService(Options{
		Store:              st,
		StateDir:           filepath.Join(tmp, "state"),
		DefaultWorkspace:   filepath.Join(tmp, "AstrorderWorkspace"),
		OnboardingInjector: injector,
		DaemonReloader:     &stubDaemonReloader{reloaded: true, detail: "ok"},
		LocalAgentConnector: func(ctx context.Context, kind string) error {
			connectedKind = kind
			_, upErr := st.UpsertAgent(ctx, map[string]any{
				"id":            "local-codex",
				"kind":          "codex",
				"name":          "Codex",
				"status":        "ready",
				"connection_id": "local",
			})
			return upErr
		},
	})
	defer svc.Close(context.Background())

	res, err := svc.ConfigureOnboarding(context.Background(), OnboardingConfigureRequest{
		EnvironmentID:      "local",
		AgentKind:          "codex",
		Model:              "gpt-5.4",
		SkipKey:            true,
		InjectCapabilities: true,
	})
	if err != nil {
		t.Fatalf("ConfigureOnboarding failed: %v", err)
	}
	if connectedKind != "codex" {
		t.Fatalf("expected LocalAgentConnector to be called for codex, got %q", connectedKind)
	}
	if res.AgentID != "local-codex" || res.UniversalLLMMode != "agent" || !res.CLIReady || !injector.called {
		t.Fatalf("expected auto-connected agent_id + universal LLM + CLI injection, got %+v", res)
	}
	if enabled := st.ReadEnabledAgentKinds(context.Background()); !enabled["codex"] {
		t.Fatalf("expected agent-codex plugin to be re-enabled, got %+v", enabled)
	}
}
