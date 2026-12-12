package capabilities

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"

	"astrorder.dev/app-server/internal/agentskill"
	"astrorder.dev/app-server/internal/capabilities/officialskills"
	"astrorder.dev/app-server/internal/envtarget"
)

const (
	astrorderPluginPackName            = "astrorder-skills"
	astrorderPluginPackVersion         = "1.0.0"
	astrorderCodexPluginID             = astrorderPluginPackName + "@" + astrorderPluginPackName
	astrorderPluginPackManifestVersion = 2
	agentPluginsSchemaV1               = "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json"
)

// pluginPackManifest is stored at <pluginPackRoot>/astrorder-skill-manifest.json
// and tracks the single shared aoa binary plus all bundled SKILL.md entries.
type pluginPackManifest struct {
	Owner      string            `json:"owner"`
	Version    int               `json:"version"`
	Agent      string            `json:"agent"`
	CallerHash string            `json:"caller_hash"`
	BinName    string            `json:"bin_name,omitempty"`
	Skills     map[string]string `json:"skills"` // skillName -> pluginID ("" for builtin official skills)
	Files      map[string]string `json:"files"`
	FileSizes  map[string]int64  `json:"file_sizes,omitempty"`
}

type packSkillSpec struct {
	Name        string
	PluginID    string // "" for official core skills
	RawContent  string
	RequiresCLI bool
}

func supportsPluginPack(agent string) bool {
	return agent == "codex" || agent == "hermes" || agent == "antigravity"
}

func pluginPackRoot(home, agent string) string {
	if home == "" {
		return ""
	}
	switch agent {
	case "codex":
		return path.Join(home, "plugins/cache", astrorderPluginPackName, astrorderPluginPackName, astrorderPluginPackVersion)
	case "hermes", "antigravity":
		return path.Join(home, "plugins", astrorderPluginPackName)
	default:
		return ""
	}
}

func codexSkillsMarketplaceDir(home string) string {
	return path.Join(home, "astrorder-skills-marketplace")
}

func isWindowsStyleHome(home string) bool {
	return len(home) > 1 && home[1] == ':'
}

func formatNativePath(home, slashPath string) string {
	if isWindowsStyleHome(home) {
		return strings.ReplaceAll(slashPath, "/", `\`)
	}
	return slashPath
}

// renderPluginPackSkillMD renders a SKILL.md for inclusion inside the unified
// astrorder-skills plugin pack, pointing directly at the pack's single shared
// scripts/aoa(.exe) executable.
func renderPluginPackSkillMD(rawContent, home, packRoot, binName string) []byte {
	return renderSharedCLISkillMD(rawContent, home, path.Join(packRoot, "scripts"), binName)
}

// renderLooseSkillMD renders a standalone SKILL.md that shares the single
// Agent-home CLI at <home>/bin/aoa(.exe) instead of copying a binary per skill.
func renderLooseSkillMD(rawContent, home, binName string) []byte {
	return renderSharedCLISkillMD(rawContent, home, path.Join(home, "bin"), binName)
}

func renderSharedCLISkillMD(rawContent, home, sharedBinDir, binName string) []byte {
	rendered := string(officialskills.RenderSkillContent(rawContent, home))
	if binName == "" {
		if isWindowsStyleHome(home) {
			binName = "aoa.exe"
		} else {
			binName = "aoa"
		}
	}
	sharedBinSlash := path.Join(sharedBinDir, binName)
	sharedBinNative := formatNativePath(home, sharedBinSlash)

	hasPlaceholder := strings.Contains(rendered, "<skill_dir>/scripts/aoa")
	if hasPlaceholder {
		winBin := strings.ReplaceAll(path.Join(sharedBinDir, "aoa.exe"), "/", `\`)
		unixBin := path.Join(sharedBinDir, "aoa")
		rendered = strings.ReplaceAll(rendered, "<skill_dir>/scripts/aoa.exe", winBin)
		rendered = strings.ReplaceAll(rendered, "<skill_dir>/scripts/aoa", unixBin)
	}
	var headerLines []string
	if !hasPlaceholder {
		headerLines = append(headerLines, fmt.Sprintf("> Shared Astrorder CLI (`aoa`): `%s` (run this exact path, not bare `aoa`).", sharedBinNative))
	}
	if !strings.Contains(rendered, "BypassSandbox") {
		headerLines = append(headerLines, fmt.Sprintf("> **Sandbox note**: Always run `%s` outside the workspace sandbox (e.g. `BypassSandbox: true`); sandboxed runs hide credentials outside the repo and block Astrorder's HTTP API (`Missing Astrorder agent token`).", sharedBinNative))
	}
	if len(headerLines) > 0 {
		note := "\n" + strings.Join(headerLines, "\n") + "\n"
		if idx := strings.Index(rendered, "\n---\n"); idx >= 0 {
			insertAt := idx + len("\n---\n")
			rendered = rendered[:insertAt] + note + rendered[insertAt:]
		} else {
			rendered = note + "\n" + rendered
		}
	}
	return []byte(rendered)
}

const sharedCLIManifestFile = "astrorder-cli-manifest.json"

type sharedCLIManifest struct {
	Owner      string `json:"owner"`
	Version    int    `json:"version"`
	Agent      string `json:"agent"`
	CallerHash string `json:"caller_hash"`
	BinName    string `json:"bin_name"`
	SHA256     string `json:"sha256"`
	Size       int64  `json:"size"`
}

func sharedLooseCLIDir(home string) string {
	return path.Join(home, "bin")
}

func readSharedLooseCLIManifest(ctx context.Context, env envtarget.Env, home string) (sharedCLIManifest, bool) {
	mp := path.Join(sharedLooseCLIDir(home), sharedCLIManifestFile)
	if checkOfficialTarget(ctx, env, home, mp) != nil {
		return sharedCLIManifest{}, false
	}
	raw, err := env.Read(ctx, mp)
	if err != nil {
		return sharedCLIManifest{}, false
	}
	var m sharedCLIManifest
	if json.Unmarshal(raw, &m) != nil ||
		m.Owner != officialManifestOwner ||
		m.Version != officialManifestVersion ||
		!isSupportedCLIBinaryName(m.BinName) ||
		m.SHA256 == "" {
		return sharedCLIManifest{}, false
	}
	return m, true
}

// ensureSharedLooseCLI installs or updates the single shared <home>/bin/aoa(.exe)
// used by all standalone (loose) skills in this Agent home.
func ensureSharedLooseCLI(
	ctx context.Context,
	env envtarget.Env,
	home, agent, binName string,
	binary []byte,
	callerHash string,
	verifyMode int,
) (binPath string, changed bool, err error) {
	if !isSupportedCLIBinaryName(binName) || len(binary) == 0 {
		return "", false, envtarget.Errorf(422, "CLI 制品无效")
	}
	effectiveName := canonicalCLIBinaryName(binName)
	// Preserve explicit caller-provided name in unit tests that mock astrorder-agent.
	if binName == "astrorder-agent" || binName == "astrorder-agent.exe" {
		effectiveName = binName
	}
	binDir := sharedLooseCLIDir(home)
	binPath = path.Join(binDir, effectiveName)
	manifestPath := path.Join(binDir, sharedCLIManifestFile)
	if err := checkOfficialTarget(ctx, env, home, binPath); err != nil {
		return "", false, err
	}
	if err := checkOfficialTarget(ctx, env, home, manifestPath); err != nil {
		return "", false, err
	}
	wantHash := payloadHash(binary)
	wantSize := int64(len(binary))

	old, hasOld := readSharedLooseCLIManifest(ctx, env, home)
	probe, pErr := inspectInstalledFile(ctx, env, home, binPath)
	if pErr != nil {
		return "", false, pErr
	}
	binOK := probe.Exists && probe.Size == wantSize && probe.SHA256 == wantHash && probe.Exec
	manifestOK := hasOld && old.Agent == agent && old.CallerHash == callerHash && old.BinName == effectiveName && old.SHA256 == wantHash && old.Size == wantSize
	if binOK && manifestOK {
		cacheVerifiedCLI(ctx, env.Target().ID, agent, effectiveName, binary, binPath)
		return binPath, false, nil
	}

	if !binOK {
		if _, err := writeVerifiedFileAtomic(ctx, env, home, binPath, binary, 0755); err != nil {
			return "", false, err
		}
	}
	if verifyMode != packVerifyNone {
		switch verifyMode {
		case packVerifyQuick:
			err = verifyCLIExecutable(ctx, env, home, binPath, wantHash, wantSize)
		default:
			err = verifyExecutableCLI(ctx, env, home, binPath, wantHash)
		}
		if err != nil {
			return "", false, err
		}
	}
	nextManifest, err := json.MarshalIndent(sharedCLIManifest{
		Owner:      officialManifestOwner,
		Version:    officialManifestVersion,
		Agent:      agent,
		CallerHash: callerHash,
		BinName:    effectiveName,
		SHA256:     wantHash,
		Size:       wantSize,
	}, "", "  ")
	if err != nil {
		return "", false, err
	}
	if _, err := writeVerifiedFileAtomic(ctx, env, home, manifestPath, append(nextManifest, '\n'), 0644); err != nil {
		return "", false, err
	}
	// Remove obsolete binary name in <home>/bin/ when migrating astrorder-agent -> aoa.
	for _, legacy := range supportedCLIBinaryNames {
		if legacy == effectiveName {
			continue
		}
		legacyPath := path.Join(binDir, legacy)
		if checkOfficialTarget(ctx, env, home, legacyPath) == nil {
			_ = env.Remove(ctx, legacyPath)
		}
	}
	cacheVerifiedCLI(ctx, env.Target().ID, agent, effectiveName, binary, binPath)
	return binPath, true, nil
}

func portablePluginManifestJSON() []byte {
	payload := map[string]any{
		"$schema":     agentPluginsSchemaV1,
		"name":        astrorderPluginPackName,
		"version":     astrorderPluginPackVersion,
		"description": "Astrorder official and enabled plugin skills bundle with a single shared aoa CLI",
		"author": map[string]string{
			"name": "Astrorder",
		},
	}
	raw, _ := json.MarshalIndent(payload, "", "  ")
	return append(raw, '\n')
}

func codexPluginManifestJSON() []byte {
	payload := map[string]any{
		"name":        astrorderPluginPackName,
		"version":     astrorderPluginPackVersion,
		"description": "星序官方与已启用插件技能包（共享单一 aoa CLI，按需加载）",
		"skills":      "./skills/",
		"interface": map[string]any{
			"displayName":      "Astrorder · 星序技能包",
			"shortDescription": "星序官方与已启用插件技能合集（单一共享 aoa CLI）",
		},
	}
	raw, _ := json.MarshalIndent(payload, "", "  ")
	return append(raw, '\n')
}

func codexMarketplaceJSON() []byte {
	payload := map[string]any{
		"name": astrorderPluginPackName,
		"interface": map[string]any{
			"displayName": "星序技能插件源",
		},
		"plugins": []map[string]any{
			{
				"name": astrorderPluginPackName,
				"source": map[string]any{
					"source": "local",
					"path":   "./plugins/" + astrorderPluginPackName,
				},
				"policy": map[string]any{
					"installation":   "AVAILABLE",
					"authentication": "ON_USE",
				},
				"category": "Productivity",
			},
		},
	}
	raw, _ := json.MarshalIndent(payload, "", "  ")
	return append(raw, '\n')
}

func readPluginPackManifest(ctx context.Context, env envtarget.Env, home, packRoot string) (pluginPackManifest, bool) {
	mp := path.Join(packRoot, officialManifestFile)
	if checkOfficialTarget(ctx, env, home, mp) != nil {
		return pluginPackManifest{}, false
	}
	raw, err := env.Read(ctx, mp)
	if err != nil {
		return pluginPackManifest{}, false
	}
	var m pluginPackManifest
	if json.Unmarshal(raw, &m) != nil ||
		m.Owner != officialManifestOwner ||
		m.Version != astrorderPluginPackManifestVersion {
		return pluginPackManifest{}, false
	}
	if m.Skills == nil {
		m.Skills = map[string]string{}
	}
	if m.Files == nil {
		m.Files = map[string]string{}
	}
	if m.FileSizes == nil {
		m.FileSizes = map[string]int64{}
	}
	return m, true
}

// buildDesiredPackSkills collects all official builtin skills plus all
// currently enabled plugin skills into a deduplicated sorted list.
func buildDesiredPackSkills(validPluginSkills []PluginSkill) []packSkillSpec {
	out := make([]packSkillSpec, 0, len(officialskills.ListOfficialSkills())+len(validPluginSkills))
	for _, sk := range officialskills.ListOfficialSkills() {
		out = append(out, packSkillSpec{
			Name:        sk.Name,
			PluginID:    "",
			RawContent:  sk.Content,
			RequiresCLI: sk.RequiresCLI,
		})
	}
	for _, ps := range validPluginSkills {
		out = append(out, packSkillSpec{
			Name:        ps.Name,
			PluginID:    ps.PluginID,
			RawContent:  ps.Content,
			RequiresCLI: true,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// syncPluginPack atomically synchronizes the unified astrorder-skills plugin
// pack for one (env, home, agent), writes the single shared aoa binary once,
// activates the plugin in the runtime's native config, and cleans up obsolete
// loose Astrorder-managed directories under <home>/skills/.
//
// When replaceAllSkills is false (single-skill dispatch), existing skills in
// the pack manifest are preserved and desiredSpecs are merged in.
const (
	packVerifyNone     = 0
	packVerifyQuick    = 1 // auto-sync: verify hash/size + --help
	packVerifyComplete = 2 // SessionCLI: verify hash + --help + invoke + browser eval
)

func syncPluginPack(
	ctx context.Context,
	env envtarget.Env,
	home, agent string,
	callerRaw []byte,
	binName string,
	bundledBin []byte,
	desiredSpecs []packSkillSpec,
	replaceAllSkills bool,
	verifyMode int,
) (updatedSkills []string, removedSkills []string, unchanged int, err error) {
	if !supportsPluginPack(agent) {
		return nil, nil, 0, envtarget.Errorf(422, "Agent %s 不支持插件包模式", agent)
	}
	if _, vErr := validateStaticCallerJSON(callerRaw); vErr != nil {
		return nil, nil, 0, envtarget.Errorf(422, "目标身份绑定无效：%v", vErr)
	}
	packRoot := pluginPackRoot(home, agent)
	if checkOfficialTarget(ctx, env, home, packRoot) != nil {
		return nil, nil, 0, envtarget.Errorf(422, "插件包目录路径校验失败")
	}

	oldManifest, hasOld := readPluginPackManifest(ctx, env, home, packRoot)
	if hasOld && oldManifest.Agent != "" && oldManifest.Agent != agent {
		return nil, nil, 0, envtarget.Errorf(409, "目标插件包清单与 Agent 绑定冲突")
	}

	callerHash := payloadHash(callerRaw)
	wantCallerSize := int64(len(callerRaw))
	wantBinHash := ""
	wantBinSize := int64(len(bundledBin))
	if binName != "" && len(bundledBin) > 0 {
		wantBinHash = payloadHash(bundledBin)
	}

	// 1. Assemble target files for the pack.
	files := map[string][]byte{
		"plugin.json":         portablePluginManifestJSON(),
		agentskill.CallerFile: callerRaw,
	}
	if agent == "codex" {
		files[".codex-plugin/plugin.json"] = codexPluginManifestJSON()
	}

	effectiveBinName := binName
	if effectiveBinName == "" && hasOld {
		effectiveBinName = oldManifest.BinName
	}
	relBin := ""
	if wantBinHash != "" && effectiveBinName != "" {
		relBin = "scripts/" + effectiveBinName
		files[relBin] = bundledBin
	}

	newSkills := map[string]string{}
	if !replaceAllSkills && hasOld {
		for k, v := range oldManifest.Skills {
			newSkills[k] = v
		}
		for rel, h := range oldManifest.Files {
			if strings.HasPrefix(rel, "skills/") && strings.HasSuffix(rel, "/SKILL.md") {
				// Preserve untouched skills in manifest metadata; overwritten below if in desiredSpecs.
				_ = h
			}
		}
	}
	for _, spec := range desiredSpecs {
		newSkills[spec.Name] = spec.PluginID
		relMD := path.Join("skills", spec.Name, "SKILL.md")
		files[relMD] = renderPluginPackSkillMD(spec.RawContent, home, packRoot, effectiveBinName)
	}

	// 2. Write only changed files atomically (0-byte probe for binary & caller, content compare for docs).
	keys := make([]string, 0, len(files))
	for rel := range files {
		keys = append(keys, rel)
	}
	sort.Strings(keys)

	type fileBackup struct {
		data   []byte
		exists bool
		mode   fs.FileMode
	}
	backups := map[string]fileBackup{}
	written := []string{}
	defer func() {
		if err == nil {
			return
		}
		for i := len(written) - 1; i >= 0; i-- {
			rel := written[i]
			full := path.Join(packRoot, rel)
			b, ok := backups[rel]
			if ok && b.exists {
				_, _ = writeVerifiedFileAtomic(ctx, env, home, full, b.data, b.mode)
			} else {
				_ = env.Remove(ctx, full)
			}
		}
		if !hasOld {
			_ = env.RemoveAll(ctx, packRoot)
		}
	}()

	anyChanged := !hasOld || oldManifest.CallerHash != callerHash || oldManifest.BinName != effectiveBinName
	binChanged := false
	callerChanged := false
	for _, rel := range keys {
		full := path.Join(packRoot, rel)
		wantData := files[rel]
		wantHash := payloadHash(wantData)
		wantSize := int64(len(wantData))
		isBin := strings.HasPrefix(rel, "scripts/")
		mode := fs.FileMode(0644)
		if isBin {
			mode = 0755
		}

		needWrite := true
		if isBin || rel == agentskill.CallerFile {
			probe, pErr := inspectInstalledFile(ctx, env, home, full)
			if pErr != nil {
				return nil, nil, 0, pErr
			}
			if probe.Exists && probe.Size == wantSize && probe.SHA256 == wantHash && (!isBin || probe.Exec) {
				needWrite = false
			} else if probe.Exists {
				if prev, rErr := env.Read(ctx, full); rErr == nil {
					backups[rel] = fileBackup{data: prev, exists: true, mode: mode}
				}
			}
		} else {
			if existing, rErr := env.Read(ctx, full); rErr == nil {
				if int64(len(existing)) == wantSize && payloadHash(existing) == wantHash {
					needWrite = false
				} else {
					backups[rel] = fileBackup{data: existing, exists: true, mode: mode}
				}
			}
		}
		if !needWrite {
			if strings.HasPrefix(rel, "skills/") && strings.HasSuffix(rel, "/SKILL.md") {
				unchanged++
			}
			continue
		}
		anyChanged = true
		if isBin {
			binChanged = true
		}
		if rel == agentskill.CallerFile {
			callerChanged = true
		}
		if replaced, wErr := writeVerifiedFileAtomic(ctx, env, home, full, wantData, mode); wErr != nil {
			if replaced {
				written = append(written, rel)
			}
			return nil, nil, 0, wErr
		} else if replaced {
			written = append(written, rel)
		}
		if strings.HasPrefix(rel, "skills/") && strings.HasSuffix(rel, "/SKILL.md") {
			skillName := strings.Split(rel, "/")[1]
			updatedSkills = append(updatedSkills, skillName)
		}
	}
	if (binChanged || callerChanged) && len(updatedSkills) == 0 {
		updatedSkills = append(updatedSkills, astrorderPluginPackName)
	}

	// 3. Remove skills dropped from the pack (when syncing full set).
	if replaceAllSkills && hasOld {
		for oldSkill := range oldManifest.Skills {
			if _, stillWanted := newSkills[oldSkill]; stillWanted {
				continue
			}
			staleDir := path.Join(packRoot, "skills", oldSkill)
			if checkOfficialTarget(ctx, env, home, staleDir) == nil {
				_ = env.RemoveAll(ctx, staleDir)
				removedSkills = append(removedSkills, oldSkill)
				anyChanged = true
			}
			if agent == "codex" {
				staleMktDir := path.Join(codexSkillsMarketplaceDir(home), "plugins", astrorderPluginPackName, "skills", oldSkill)
				if checkOfficialTarget(ctx, env, home, staleMktDir) == nil {
					_ = env.RemoveAll(ctx, staleMktDir)
				}
			}
		}
	}

	// 4. Verify executable once if requested and binary was written or newly provisioned.
	if verifyMode != packVerifyNone && relBin != "" && (binChanged || !hasOld) {
		binPath := path.Join(packRoot, relBin)
		switch verifyMode {
		case packVerifyQuick:
			err = verifyCLIExecutable(ctx, env, home, binPath, wantBinHash, wantBinSize)
		default:
			err = verifyExecutableCLI(ctx, env, home, binPath, wantBinHash)
		}
		if err != nil {
			return nil, nil, 0, err
		}
		cacheVerifiedCLI(ctx, env.Target().ID, agent, effectiveBinName, bundledBin, binPath)
	} else if relBin != "" {
		cacheVerifiedCLI(ctx, env.Target().ID, agent, effectiveBinName, bundledBin, path.Join(packRoot, relBin))
	}

	// Remove legacy scripts/astrorder-agent(.exe) inside plugin pack once migrated to aoa.
	if hasOld && relBin != "" {
		removeObsoleteLegacyCLIs(ctx, env, home, packRoot, oldManifest.Files, map[string]string{relBin: wantBinHash})
	}

	// 5. Commit pack manifest when anything changed or file hashes differ.
	nextManifest := pluginPackManifest{
		Owner:      officialManifestOwner,
		Version:    astrorderPluginPackManifestVersion,
		Agent:      agent,
		CallerHash: callerHash,
		BinName:    effectiveBinName,
		Skills:     newSkills,
		Files:      map[string]string{},
		FileSizes:  map[string]int64{},
	}
	if !replaceAllSkills && hasOld {
		for rel, h := range oldManifest.Files {
			nextManifest.Files[rel] = h
		}
		for rel, sz := range oldManifest.FileSizes {
			nextManifest.FileSizes[rel] = sz
		}
	}
	for rel, data := range files {
		nextManifest.Files[rel] = payloadHash(data)
		nextManifest.FileSizes[rel] = int64(len(data))
	}
	if relBin != "" {
		nextManifest.Files[relBin] = wantBinHash
		nextManifest.FileSizes[relBin] = wantBinSize
	}
	nextManifest.Files[agentskill.CallerFile] = callerHash
	nextManifest.FileSizes[agentskill.CallerFile] = wantCallerSize

	manifestRaw, err := json.MarshalIndent(nextManifest, "", "  ")
	if err != nil {
		return nil, nil, 0, err
	}
	manifestRaw = append(manifestRaw, '\n')
	manifestPath := path.Join(packRoot, officialManifestFile)
	if anyChanged || !hasOld {
		if existing, rErr := env.Read(ctx, manifestPath); rErr != nil || !bytes.Equal(existing, manifestRaw) {
			if _, wErr := writeVerifiedFileAtomic(ctx, env, home, manifestPath, manifestRaw, 0644); wErr != nil {
				return nil, nil, 0, wErr
			}
		}
	}

	// 6. Activate plugin pack natively in runtime configuration.
	if err := activatePluginPack(ctx, env, home, agent, desiredSpecs, packRoot, effectiveBinName); err != nil {
		return nil, nil, 0, err
	}

	// 7. Clean up obsolete loose Astrorder-managed skill directories under <home>/skills/.
	if replaceAllSkills {
		cleanupLegacyLooseManagedSkills(ctx, env, home, agent, nil)
	} else {
		names := make([]string, 0, len(desiredSpecs))
		for _, spec := range desiredSpecs {
			names = append(names, spec.Name)
		}
		cleanupLegacyLooseManagedSkills(ctx, env, home, agent, names)
	}

	return updatedSkills, removedSkills, unchanged, nil
}

func activatePluginPack(ctx context.Context, env envtarget.Env, home, agent string, specs []packSkillSpec, packRoot, binName string) error {
	switch agent {
	case "hermes":
		cfgPath := path.Join(home, "config.yaml")
		raw, err := env.Read(ctx, cfgPath)
		if err != nil {
			if errors.Is(err, envtarget.ErrNotExist) {
				// No config.yaml yet (e.g. minimal test env): Hermes still scans plugins/ once initialized.
				return nil
			}
			return err
		}
		next, err := setHermesPlugin(raw, astrorderPluginPackName, true, false)
		if err != nil {
			return err
		}
		if !bytes.Equal(raw, next) {
			if _, err := writeVerifiedFileAtomic(ctx, env, home, cfgPath, next, 0600); err != nil {
				return err
			}
		}
		return nil

	case "codex":
		// Maintain the local marketplace descriptor pointing to ./plugins/astrorder-skills
		// so `codex plugin marketplace list` and Codex runtime both recognize the plugin cleanly.
		mktDir := codexSkillsMarketplaceDir(home)
		mktFiles := map[string][]byte{
			path.Join(mktDir, ".agents/plugins/marketplace.json"):                                      codexMarketplaceJSON(),
			path.Join(mktDir, "plugins", astrorderPluginPackName, ".codex-plugin/plugin.json"):         codexPluginManifestJSON(),
			path.Join(mktDir, "plugins", astrorderPluginPackName, "plugin.json"):                       portablePluginManifestJSON(),
		}
		for _, spec := range specs {
			rel := path.Join(mktDir, "plugins", astrorderPluginPackName, "skills", spec.Name, "SKILL.md")
			mktFiles[rel] = renderPluginPackSkillMD(spec.RawContent, home, packRoot, binName)
		}
		mktKeys := make([]string, 0, len(mktFiles))
		for p := range mktFiles {
			mktKeys = append(mktKeys, p)
		}
		sort.Strings(mktKeys)
		for _, full := range mktKeys {
			want := mktFiles[full]
			if existing, rErr := env.Read(ctx, full); rErr == nil && bytes.Equal(existing, want) {
				continue
			}
			if _, wErr := writeVerifiedFileAtomic(ctx, env, home, full, want, 0644); wErr != nil {
				return wErr
			}
		}

		// Register [marketplaces.astrorder-skills] and [plugins."astrorder-skills@astrorder-skills"] in config.toml.
		cfgPath := path.Join(home, "config.toml")
		raw, err := env.Read(ctx, cfgPath)
		if err != nil && !errors.Is(err, envtarget.ErrNotExist) {
			return err
		}
		if len(raw) > 0 {
			if _, pErr := parseTOML(raw); pErr != nil {
				return pErr
			}
		}
		doc := newTOMLDoc(raw)
		mktSource := formatNativePath(home, mktDir)
		doc.setKey([]string{"marketplaces", astrorderPluginPackName}, "source_type", encodeValue("local"))
		doc.setKey([]string{"marketplaces", astrorderPluginPackName}, "source", encodeValue(mktSource))
		doc.setKey([]string{"plugins", astrorderCodexPluginID}, "enabled", encodeValue(true))
		next := doc.bytes()
		if !bytes.Equal(raw, next) {
			if _, err := writeVerifiedFileAtomic(ctx, env, home, cfgPath, next, 0600); err != nil {
				return err
			}
		}

		// Remove ancient MCP-based astrorder/SKILL.md inside astrorder@astrorder-local if present.
		cleanupStaleCodexObserverMCPSkill(ctx, env, home)
		return nil

	case "antigravity":
		// Antigravity automatically discovers <agy_root>/plugins/astrorder-skills/plugin.json + skills/.
		return nil
	default:
		return nil
	}
}

// cleanupLegacyLooseManagedSkills removes old Astrorder-managed loose skill
// folders under <home>/skills/ once migrated into the unified plugin pack.
// Only folders carrying a valid Astrorder manifest are ever removed; user
// skills without an Astrorder manifest are never touched.
func cleanupLegacyLooseManagedSkills(ctx context.Context, env envtarget.Env, home, agent string, onlyNames []string) {
	skillsDir := path.Join(home, "skills")
	var candidates []string
	if len(onlyNames) > 0 {
		candidates = onlyNames
	} else {
		entries, err := env.ListDir(ctx, skillsDir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if e.Dir && !strings.HasPrefix(e.Name, ".") {
				candidates = append(candidates, e.Name)
			}
		}
	}
	for _, name := range candidates {
		folder := path.Join(skillsDir, name)
		if checkOfficialTarget(ctx, env, home, folder) != nil {
			continue
		}
		removeManagedLooseSkillDirSafely(ctx, env, home, folder, agent)
	}
}

func hasUnmanagedLooseSkillDir(ctx context.Context, env envtarget.Env, home, skillName string) bool {
	folder := path.Join(home, "skills", skillName)
	if checkOfficialTarget(ctx, env, home, folder) != nil {
		return false
	}
	if _, managed := readManagedSkillManifest(ctx, env, home, folder); managed {
		return false
	}
	if !env.IsDir(ctx, folder) {
		if _, err := env.Read(ctx, path.Join(folder, "SKILL.md")); err == nil {
			return true
		}
		return false
	}
	entries, err := env.ListDir(ctx, folder)
	return err == nil && len(entries) > 0
}

func removeManagedLooseSkillDirSafely(ctx context.Context, env envtarget.Env, home, folder, agent string) {
	if manifest, ok := readManagedSkillManifest(ctx, env, home, folder); ok {
		if manifest.Agent != "" && manifest.Agent != agent {
			return
		}
		for rel := range manifest.Files {
			full := path.Join(folder, rel)
			if checkOfficialTarget(ctx, env, home, full) == nil {
				_ = env.Remove(ctx, full)
			}
		}
		for _, extraRel := range []string{
			agentskill.CallerFile,
			"scripts/aoa",
			"scripts/aoa.exe",
			"scripts/astrorder-agent",
			"scripts/astrorder-agent.exe",
		} {
			full := path.Join(folder, extraRel)
			if checkOfficialTarget(ctx, env, home, full) == nil {
				_ = env.Remove(ctx, full)
			}
		}
		_ = env.Remove(ctx, path.Join(folder, officialManifestFile))
		scriptsDir := path.Join(folder, "scripts")
		if entries, err := env.ListDir(ctx, scriptsDir); err == nil && len(entries) == 0 {
			_ = env.RemoveAll(ctx, scriptsDir)
		}
		if entries, err := env.ListDir(ctx, folder); err == nil && len(entries) == 0 {
			_ = env.RemoveAll(ctx, folder)
		}
		return
	}
	// Legacy combined directory <home>/skills/astrorder with agentskill.ManifestFile.
	if path.Base(folder) == "astrorder" {
		legacyManifestPath := path.Join(folder, agentskill.ManifestFile)
		if checkOfficialTarget(ctx, env, home, legacyManifestPath) == nil {
			if raw, err := env.Read(ctx, legacyManifestPath); err == nil {
				var m agentskill.Manifest
				if json.Unmarshal(raw, &m) == nil && m.Owner == agentskill.ManifestOwner && (m.Runtime == "" || m.Runtime == agent) {
					_ = env.RemoveAll(ctx, folder)
				}
			}
		}
	}
}

func cleanupStaleCodexObserverMCPSkill(ctx context.Context, env envtarget.Env, home string) {
	candidates := []string{
		path.Join(home, "astrorder-observer/marketplace/plugins/astrorder/skills/astrorder"),
	}
	cacheVersionsDir := path.Join(home, "plugins/cache/astrorder-local/astrorder")
	if entries, err := env.ListDir(ctx, cacheVersionsDir); err == nil {
		for _, e := range entries {
			if e.Dir && !strings.HasPrefix(e.Name, ".") {
				candidates = append(candidates, path.Join(cacheVersionsDir, e.Name, "skills/astrorder"))
			}
		}
	}
	for _, dir := range candidates {
		mdPath := path.Join(dir, "SKILL.md")
		if checkOfficialTarget(ctx, env, home, mdPath) != nil {
			continue
		}
		if raw, err := env.Read(ctx, mdPath); err == nil && (strings.Contains(string(raw), "mcp:astrorder") || strings.Contains(string(raw), "Astrorder")) {
			_ = env.RemoveAll(ctx, dir)
		}
	}
}
