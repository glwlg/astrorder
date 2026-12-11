package agentcli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInstallationEnvironmentLoadsOnlyOwnHome(t *testing.T) {
	home := t.TempDir()
	exe := filepath.Join(home, "skills", "astrorder-browser", "scripts", "astrorder-agent")
	if err := os.WriteFile(filepath.Join(home, "astrorder-transport.json"), []byte(`{"url":"http://host:30001","token":"fixture"}`), 0600); err != nil {
		t.Fatal(err)
	}
	lookup, err := installationEnvironment(func(string) (string, bool) { return "", false }, exe, os.ReadFile)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"ASTRORDER_AGENT_URL": "http://host:30001", "ASTRORDER_AGENT_TOKEN": "fixture", "ASTRORDER_CALLER_CONFIG": filepath.Join(home, "astrorder-caller.json")} {
		got, ok := lookup(key)
		if !ok || got != want {
			t.Fatalf("%s missing or incorrect", key)
		}
	}
	if _, ok := lookup("CODEX_THREAD_ID"); ok {
		t.Fatal("session identity must remain runtime supplied")
	}
	override, err := installationEnvironment(func(k string) (string, bool) { return "explicit", k == "ASTRORDER_AGENT_URL" }, exe, os.ReadFile)
	if err != nil {
		t.Fatal(err)
	}
	if value, _ := override("ASTRORDER_AGENT_URL"); value != "explicit" {
		t.Fatal("explicit setting lost")
	}
}

func TestInstallationEnvironmentSupportsPluginPackLayouts(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "astrorder-transport.json"), []byte(`{"url":"http://host:30001","token":"tok"}`), 0600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		exe  string
		want bool
	}{
		{"shared agent-home bin", filepath.Join(home, "bin", "aoa"), true},
		{"shared agent-home bin windows", filepath.Join(home, "bin", "aoa.exe"), true},
		{"hermes/agy plugin pack", filepath.Join(home, "plugins", "astrorder-skills", "scripts", "aoa"), true},
		{"codex plugin cache", filepath.Join(home, "plugins", "cache", "astrorder-skills", "astrorder-skills", "1.0.0", "scripts", "aoa.exe"), true},
		{"codex local marketplace", filepath.Join(home, "astrorder-skills-marketplace", "plugins", "astrorder-skills", "scripts", "aoa"), true},
		{"unrelated directory", filepath.Join(home, "random", "bin", "scripts", "aoa"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lookup, err := installationEnvironment(func(string) (string, bool) { return "", false }, tc.exe, os.ReadFile)
			if err != nil {
				t.Fatal(err)
			}
			gotURL, ok := lookup("ASTRORDER_AGENT_URL")
			if ok != tc.want {
				t.Fatalf("ok=%v want=%v (url=%q)", ok, tc.want, gotURL)
			}
			if tc.want {
				gotCaller, _ := lookup("ASTRORDER_CALLER_CONFIG")
				if gotCaller != filepath.Join(home, "astrorder-caller.json") {
					t.Fatalf("caller=%q want=%q", gotCaller, filepath.Join(home, "astrorder-caller.json"))
				}
			}
		})
	}
}
