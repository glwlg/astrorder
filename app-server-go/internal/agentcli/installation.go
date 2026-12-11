package agentcli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// installationHome resolves the agent home directory adjacent to this
// executable for Astrorder's known installation layouts. It never searches
// cwd or another runtime's profile.
func installationHome(executable string) (string, bool) {
	scriptsDir := filepath.Dir(executable)
	if filepath.Base(scriptsDir) == "bin" {
		// Shared Agent-home CLI: <home>/bin/aoa(.exe)
		return filepath.Dir(scriptsDir), true
	}
	if filepath.Base(scriptsDir) != "scripts" {
		return "", false
	}
	parent := filepath.Dir(scriptsDir)      // <skill> or <plugin> or <ver>
	grand := filepath.Dir(parent)           // skills | plugins | <plugin>
	great := filepath.Dir(grand)            // <home> | <home> | <mkt>
	switch {
	case filepath.Base(grand) == "skills":
		// Classic loose skill: <home>/skills/<skill>/scripts/aoa(.exe)
		return great, true
	case filepath.Base(grand) == "plugins":
		// Hermes / Antigravity plugin pack: <home>/plugins/<plugin>/scripts/aoa(.exe)
		if filepath.Base(great) == "astrorder-skills-marketplace" {
			return filepath.Dir(great), true
		}
		if filepath.Base(great) == "marketplace" && filepath.Base(filepath.Dir(great)) == "astrorder-observer" {
			return filepath.Dir(filepath.Dir(great)), true
		}
		return great, true
	case filepath.Base(filepath.Dir(great)) == "cache" && filepath.Base(filepath.Dir(filepath.Dir(great))) == "plugins":
		// Codex plugin cache: <home>/plugins/cache/<mkt>/<plugin>/<ver>/scripts/aoa(.exe)
		return filepath.Dir(filepath.Dir(filepath.Dir(great))), true
	default:
		return "", false
	}
}

// installationEnvironment locates only the installation adjacent to this
// executable. It never searches cwd or another runtime's profile.
func installationEnvironment(lookup EnvLookup, executable string, read func(string) ([]byte, error)) (EnvLookup, error) {
	home, ok := installationHome(executable)
	if !ok {
		return lookup, nil
	}
	raw, err := read(filepath.Join(home, "astrorder-transport.json"))
	if errors.Is(err, os.ErrNotExist) {
		return lookup, nil
	}
	if err != nil {
		return nil, errors.New("无法读取星序连接配置，请重新分发技能")
	}
	var transport struct {
		URL   string `json:"url"`
		Token string `json:"token"`
	}
	if json.Unmarshal(raw, &transport) != nil || transport.URL == "" || transport.Token == "" {
		return nil, errors.New("星序连接配置不完整，请重新分发技能")
	}
	defaults := map[string]string{"ASTRORDER_AGENT_URL": transport.URL, "ASTRORDER_AGENT_TOKEN": transport.Token, "ASTRORDER_CALLER_CONFIG": filepath.Join(home, "astrorder-caller.json")}
	return func(key string) (string, bool) {
		if v, ok := lookup(key); ok {
			return v, true
		}
		v, ok := defaults[key]
		return v, ok
	}, nil
}
