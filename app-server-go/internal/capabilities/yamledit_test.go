package capabilities

import (
	"strings"
	"testing"
)

func TestYAMLEditPreservesSyntaxAndTypes(t *testing.T) {
	data := []byte(`# user settings
model: "on" # keep quoted value
shared: &shared
  timeout: 60
other: *shared
prompt: |
  hello
  world
mcp_servers:
  demo:
    # service address
    url: 'https://old.example/mcp' # keep address comment
    enabled: false
    unknown: {nested: [one, two]}
plugins: null
`)
	in := mustInput(t, map[string]any{"name": "demo", "url": "https://new.example/mcp", "args": []any{}, "enabled": true})
	out, err := applyMCPYAML(data, in)
	if err != nil {
		t.Fatal(err)
	}
	for _, keep := range []string{"# user settings", `model: "on"`, "# keep quoted value", "&shared", "*shared", "prompt: |", "# service address", "# keep address comment", "unknown: {nested: [one, two]}"} {
		if !strings.Contains(string(out), keep) {
			t.Errorf("lost %q:\n%s", keep, out)
		}
	}
	cfg, err := parseYAMLMap(out)
	if err != nil {
		t.Fatal(err)
	}
	if cfg["model"] != "on" || asMap(cfg["other"])["timeout"] == nil || cfg["prompt"] != "hello\nworld\n" {
		t.Fatalf("untouched values changed: %#v", cfg)
	}
	entry := asMap(asMap(cfg["mcp_servers"])["demo"])
	if entry["url"] != in.URL || entry["enabled"] != nil {
		t.Fatalf("MCP edit not applied: %#v", entry)
	}
	out, err = setHermesPlugin(out, "demo", true, false)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = parseYAMLMap(out)
	if err != nil || !contains(asStrings(asMap(cfg["plugins"])["enabled"]), "demo") {
		t.Fatalf("null plugin mapping not replaced: %s, %v", out, err)
	}
}

func TestYAMLEditFlowMappingAndQuotedServerName(t *testing.T) {
	in := mustInput(t, map[string]any{"name": "demo.server", "transport": "stdio", "command": "node", "args": []any{"on", "001", "a: b", "a#b"}})
	for _, input := range []string{"", "{}\n", "mcp_servers: {}\n", "{mcp_servers: {'demo.server': {url: 'https://old.example'}}}\n"} {
		t.Run(input, func(t *testing.T) {
			out, err := applyMCPYAML([]byte(input), in)
			if err != nil {
				t.Fatal(err)
			}
			if err := verifyMCP("hermes", in)(out); err != nil {
				t.Fatalf("%v:\n%s", err, out)
			}
			out, err = removeMCPYAML(out, in.Name)
			if err != nil {
				t.Fatal(err)
			}
			if err := verifyMCPRemoved("hermes", in.Name)(out); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestYAMLEditRejectsAmbiguousDocuments(t *testing.T) {
	for _, data := range []string{"- a\n- b\n", "key: one\nkey: two\n", "a: b\n---\nc: d\n"} {
		if _, _, err := yamlParse([]byte(data)); err == nil {
			t.Errorf("accepted invalid config %q", data)
		}
	}
}

func TestYAMLEditDeleteLastBlockMCPEntryAndReadd(t *testing.T) {
	cases := []struct {
		name string
		src  string
		keep []string
	}{
		{
			name: "followed-by-comment-and-section",
			src: `model: x
mcp_servers:
  stitch:
    url: https://stitch.googleapis.com/mcp
    headers:
      X-Goog-Api-Key: secret
# ── Security ──
gateway:
  multiplex_profiles: true
`,
			keep: []string{"# ── Security ──", "multiplex_profiles: true"},
		},
		{
			name: "inline-key-comment",
			src: `model: x
mcp_servers: # managed mcp
  stitch:
    url: https://stitch.googleapis.com/mcp
gateway:
  enabled: true
`,
			keep: []string{"# managed mcp", "enabled: true"},
		},
		{
			name: "at-eof-with-trailing-comment",
			src: `model: x
mcp_servers:
  stitch:
    url: https://stitch.googleapis.com/mcp
# trailing note
`,
			keep: []string{"# trailing note"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			removed, err := removeMCPYAML([]byte(tc.src), "stitch")
			if err != nil {
				t.Fatalf("removeMCPYAML failed: %v", err)
			}
			if err := verifyMCPRemoved("hermes", "stitch")(removed); err != nil {
				t.Fatalf("verifyMCPRemoved failed: %v\n%s", err, removed)
			}
			for _, want := range tc.keep {
				if !strings.Contains(string(removed), want) {
					t.Errorf("lost %q after delete:\n%s", want, removed)
				}
			}

			// Re-adding an HTTP MCP with headers after emptying mcp_servers must succeed cleanly.
			readd := mustInput(t, map[string]any{
				"name":    "stitch",
				"url":     "http://127.0.0.1:30001/mcp/stitch",
				"headers": map[string]any{"Authorization": "Bearer gw-token"},
				"enabled": true,
			})
			added, err := applyMCPYAML(removed, readd)
			if err != nil {
				t.Fatalf("re-add applyMCPYAML failed: %v\n%s", err, removed)
			}
			if err := verifyMCP("hermes", readd)(added); err != nil {
				t.Fatalf("verifyMCP after re-add failed: %v\n%s", err, added)
			}
			removedAgain, err := removeMCPYAML(added, "stitch")
			if err != nil {
				t.Fatalf("second removeMCPYAML failed: %v\n%s", err, added)
			}
			if err := verifyMCPRemoved("hermes", "stitch")(removedAgain); err != nil {
				t.Fatalf("verifyMCPRemoved after second delete failed: %v\n%s", err, removedAgain)
			}
		})
	}
}

func TestYAMLEditRemoveLastBlockPluginEntry(t *testing.T) {
	src := `model: x
plugins:
  enabled:
    - astrorder-hermes
  entries:
    astrorder-hermes:
      allow_tool_override: false
# keep section
gateway:
  multiplex_profiles: true
`
	out, err := setHermesPlugin([]byte(src), "astrorder-hermes", false, true)
	if err != nil {
		t.Fatalf("setHermesPlugin remove failed: %v", err)
	}
	cfg, err := parseYAMLMap(out)
	if err != nil {
		t.Fatalf("invalid YAML after plugin remove: %v\n%s", err, out)
	}
	if asMap(asMap(cfg["plugins"])["entries"])["astrorder-hermes"] != nil {
		t.Fatalf("plugin entry still present:\n%s", out)
	}
	if !strings.Contains(string(out), "# keep section") || !strings.Contains(string(out), "multiplex_profiles: true") {
		t.Fatalf("lost untouched sections:\n%s", out)
	}
}
