package connections

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/store"
)

func TestVersionComparisonUsesActualRelease(t *testing.T) {
	for _, tc := range []struct {
		current, latest string
		update          bool
	}{
		{"0.163.0", "0.163.0", false}, {"0.163.0", "0.162.0", false},
		{"0.162.0", "0.163.0", true}, {"1.0.9", "1.0.60", true},
		{"1.0.60-alpha.9", "1.0.60-alpha.10", true}, {"1.0.60-alpha.1", "1.0.60", true},
		{"1.0.60", "1.0.60-alpha.1", false},
	} {
		got := compareVersionCheck(tc.current, tc.latest)
		if got.Error != "" || got.HasUpdate != tc.update {
			t.Fatalf("%+v: %+v", tc, got)
		}
	}
	if got := compareVersionCheck("1.0.60", "latest"); got.Error == "" || got.HasUpdate {
		t.Fatal(got)
	}
}

func TestGrokNativeVersionCheck(t *testing.T) {
	for _, tc := range []struct {
		raw            string
		update, failed bool
	}{
		{`{"currentVersion":"1.0.60","latestVersion":"1.0.60","updateAvailable":false,"error":null}`, false, false},
		{`{"currentVersion":"1.0.59","latestVersion":"1.0.60","updateAvailable":true,"error":null}`, true, false},
		{`{"currentVersion":"1.0.60","latestVersion":null,"updateAvailable":false,"error":"offline"}`, false, true},
		{`{"currentVersion":"1.0.60","latestVersion":"1.0.60"}`, false, true},
	} {
		got := parseGrokVersionCheck([]byte(tc.raw))
		if got.HasUpdate != tc.update || (got.Error != "") != tc.failed {
			t.Fatalf("%s: %+v", tc.raw, got)
		}
	}
}

func TestPublishedVersions(t *testing.T) {
	for _, tc := range []struct{ kind, body, want string }{
		{"codex", `{"version":"0.163.0"}`, "0.163.0"},
		{"codex", `{"version":"latest"}`, ""},
		{"codex", `invalid`, ""},
		{"hermes", `{"tag_name":"v1.0.2"}`, "1.0.2"},
		{"hermes", `{"tag_name":"latest"}`, ""},
		{"antigravity", `{"version":"1.5.29"}`, "1.5.29"},
		{"antigravity", `{}`, ""},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(tc.body)) }))
		got, err := fetchLatest(context.Background(), server.Client(), tc.kind, server.URL)
		server.Close()
		if got != tc.want || (err != nil) != (tc.want == "") {
			t.Fatalf("%s %s: got %q, %v", tc.kind, tc.body, got, err)
		}
	}
}

func TestHermesAndAgyVersionOutput(t *testing.T) {
	banner := "SSH 9.8.1\r\nHermes Agent v1.0.1 (2026.9.24) · stable · local abc\r\nPython: 3.14.9\r\nUpdate available"
	if v, current, err := parseAgentVersionOutput("hermes", banner); err != nil || current || v != "1.0.1" {
		t.Fatal(v, current, err)
	}
	if _, _, err := parseAgentVersionOutput("hermes", "Python: 3.14.9"); err == nil {
		t.Fatal("accepted Python version as Hermes")
	}
	if _, _, err := parseAgentVersionOutput("antigravity", "AGY_PLATFORM=Linux x86_64\n"); err == nil {
		t.Fatal("accepted platform without CLI version")
	}
	for platform, want := range map[string]string{
		"Linux x86_64": "linux_amd64", "Linux aarch64 musl": "linux_arm64_musl",
		"Darwin arm64": "darwin_arm64", "Linux unknown": "", "../bad amd64": "",
	} {
		out := "AGY_PLATFORM=" + platform + "\n1.5.27\n"
		v, _, err := parseAgentVersionOutput("antigravity", out)
		if got := agyPlatform("remote", out); got != want || err != nil || v != "1.5.27" {
			t.Fatalf("%s: platform=%q version=%q err=%v", platform, got, v, err)
		}
	}
}

type unknownVersion struct{}

func (unknownVersion) GetVersion(context.Context, string, string, map[string]any) (string, bool, error) {
	return "0.163.0", false, nil
}
func TestUpgradeTargetDoesNotInventLatestOrUpdate(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "versions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	_, err = st.UpsertAgent(context.Background(), map[string]any{"id": "codex", "name": "Codex", "kind": "codex", "connection_id": "local", "status": "ready"})
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(Options{Store: st, VersionExecutor: unknownVersion{}})
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	h.ServeHTTP(response, httptest.NewRequest("GET", "/api/v1/agents/upgrade/targets", nil))
	if response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	if contains := response.Body.String(); !strings.Contains(contains, `"has_update":false`) || strings.Contains(contains, `"latest_version":"latest"`) || !strings.Contains(contains, `"version_error"`) {
		t.Fatal(contains)
	}
}
