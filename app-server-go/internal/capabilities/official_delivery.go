package capabilities

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/agentskill"
	"astrorder.dev/app-server/internal/capabilities/officialskills"
	"astrorder.dev/app-server/internal/envtarget"
)

type dispatchJobCacheKey struct{}

type cachedCLIEntry struct {
	binName string
	binary  []byte
	hash    string
	path    string
}

type dispatchJobCache struct {
	mu       sync.Mutex
	prepared map[string]bool
	cli      map[string]cachedCLIEntry
}

func withDispatchJobCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, dispatchJobCacheKey{}, &dispatchJobCache{
		prepared: map[string]bool{},
		cli:      map[string]cachedCLIEntry{},
	})
}

func dispatchCacheFrom(ctx context.Context) *dispatchJobCache {
	if ctx == nil {
		return nil
	}
	c, _ := ctx.Value(dispatchJobCacheKey{}).(*dispatchJobCache)
	return c
}

func dispatchCacheTargetKey(targetID, agent string) string {
	return targetID + "\x00" + agent
}

func isDispatchCLIPrepared(ctx context.Context, targetID, agent string) bool {
	c := dispatchCacheFrom(ctx)
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.prepared[dispatchCacheTargetKey(targetID, agent)]
}

func markDispatchCLIPrepared(ctx context.Context, targetID, agent string) {
	c := dispatchCacheFrom(ctx)
	if c == nil {
		return
	}
	c.mu.Lock()
	c.prepared[dispatchCacheTargetKey(targetID, agent)] = true
	c.mu.Unlock()
}

func cachedVerifiedCLI(ctx context.Context, targetID, agent string) (string, []byte, bool) {
	c := dispatchCacheFrom(ctx)
	if c == nil {
		return "", nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.cli[dispatchCacheTargetKey(targetID, agent)]
	if !ok || entry.binName == "" || len(entry.binary) == 0 {
		return "", nil, false
	}
	return entry.binName, entry.binary, true
}

func cachedVerifiedCLIPath(ctx context.Context, targetID, agent, wantHash string) string {
	c := dispatchCacheFrom(ctx)
	if c == nil || wantHash == "" {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.cli[dispatchCacheTargetKey(targetID, agent)]
	if !ok || entry.hash != wantHash {
		return ""
	}
	return entry.path
}

func cacheVerifiedCLI(ctx context.Context, targetID, agent, binName string, binary []byte, binPath string) {
	c := dispatchCacheFrom(ctx)
	if c == nil || binName == "" || len(binary) == 0 {
		return
	}
	c.mu.Lock()
	c.cli[dispatchCacheTargetKey(targetID, agent)] = cachedCLIEntry{
		binName: binName,
		binary:  binary,
		hash:    payloadHash(binary),
		path:    binPath,
	}
	c.mu.Unlock()
}

// SkillAgent describes an implemented destination adapter, not an installation claim.
type SkillAgent struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

func registeredSkillAgents() []SkillAgent {
	return []SkillAgent{{"codex", "OpenAI Codex"}, {"hermes", "Hermes Agent"}, {"grok", "xAI Grok"}, {"antigravity", "Google Antigravity"}}
}
func skillHome(p envtarget.Paths, agent string) string {
	switch agent {
	case "codex":
		return p.Codex
	case "hermes":
		return p.Hermes
	case "grok":
		return p.Grok
	case "antigravity":
		return antigravitySkillHome(p)
	}
	return ""
}
func payloadHash(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }

const officialManifestFile = "astrorder-skill-manifest.json"

const (
	officialManifestOwner   = "astrorder-capabilities"
	officialManifestVersion = 1
)

// errOfficialCLIStale marks a hash-valid CLI that predates the commands this
// catalog installs. It is recoverable: another installed module or the legacy
// install may still provide a current binary. Tampered binaries and unreadable
// files are NOT stale and must abort the delivery.
var errOfficialCLIStale = errors.New("目标 CLI 功能陈旧")

type officialManifest struct {
	CallerHash string            `json:"caller_hash,omitempty"`
	Owner      string            `json:"owner"`
	Version    int               `json:"version"`
	Skill      string            `json:"skill"`
	Agent      string            `json:"agent"`
	PluginID   string            `json:"plugin_id,omitempty"`
	Files      map[string]string `json:"files"`
}

func (s *Service) officialSkillDelivery(name string) (func(context.Context, envtarget.Env, string) (string, string, error), error) {
	skill, ok := officialskills.GetOfficialSkill(name)
	if !ok {
		return nil, envtarget.Errorf(404, "星序官方目录没有技能 %s", name)
	}
	return func(ctx context.Context, dest envtarget.Env, agent string) (string, string, error) {
		if err := s.prepareDispatchedCLI(ctx, dest, agent); err != nil {
			return "", "", err
		}
		p, err := dest.Paths(ctx)
		if err != nil {
			return "", "", err
		}
		home := skillHome(p, agent)
		if home == "" {
			return "", "", envtarget.Errorf(422, "尚未接入此 Agent 的技能目录：%s", agent)
		}
		defer s.lock(dest.Target().ID + "|skills-dispatch|" + home + "/skills")()
		if supportsPluginPack(agent) {
			if hasUnmanagedLooseSkillDir(ctx, dest, home, skill.Name) {
				return "", "", envtarget.Errorf(409, "目标技能为用户文件或已修改，拒绝覆盖：%s", skill.Name)
			}
			callerRaw, cErr := dest.Read(ctx, path.Join(home, agentskill.CallerFile))
			if cErr != nil {
				return "", "", envtarget.Errorf(422, "目标 %s 尚未配置会话 CLI 身份绑定，请先在该 Agent 配置星序会话 CLI", agent)
			}
			var binName string
			var binary []byte
			if skill.RequiresCLI {
				var err error
				binName, binary, err = verifiedDestinationCLI(ctx, dest, home, agent)
				if err != nil {
					if errors.Is(err, errOfficialCLIStale) {
						return "", "", envtarget.Errorf(422, "%s", err.Error())
					}
					return "", "", err
				}
			}
			spec := []packSkillSpec{{Name: skill.Name, PluginID: "", RawContent: skill.Content, RequiresCLI: skill.RequiresCLI}}
			if _, _, _, err := syncPluginPack(ctx, dest, home, agent, callerRaw, binName, binary, spec, false, packVerifyNone); err != nil {
				return "", "", err
			}
			return path.Join(pluginPackRoot(home, agent), "skills", skill.Name), "已安装到星序技能插件包（共享单一 aoa CLI）并回读核验", nil
		}
		folder := path.Join(home, "skills", skill.Name)
		if err := checkOfficialTarget(ctx, dest, home, folder); err != nil {
			return "", "", err
		}
		binName := ""
		if skill.RequiresCLI {
			var binary []byte
			var err error
			binName, binary, err = verifiedDestinationCLI(ctx, dest, home, agent)
			if err != nil {
				if errors.Is(err, errOfficialCLIStale) {
					return "", "", envtarget.Errorf(422, "%s", err.Error())
				}
				return "", "", err
			}
			callerRaw, cErr := dest.Read(ctx, path.Join(home, agentskill.CallerFile))
			if cErr != nil {
				return "", "", envtarget.Errorf(422, "目标身份绑定在分发期间不可读")
			}
			if _, _, err := ensureSharedLooseCLI(ctx, dest, home, agent, binName, binary, payloadHash(callerRaw), packVerifyNone); err != nil {
				return "", "", err
			}
		}
		files := map[string][]byte{"SKILL.md": renderLooseSkillMD(skill.Content, home, binName)}
		if err := writeOfficialFiles(ctx, dest, folder, agent, skill.Name, files); err != nil {
			return "", "", err
		}
		message := "技能文件已分发并回读核验；请在目标 Agent 中加载"
		if skill.RequiresCLI {
			message = "技能文件已分发并关联共享 CLI（<home>/bin/aoa）；请在目标 Agent 中加载"
		}
		return folder, message, nil
	}, nil
}

func (s *Service) pluginSkillDelivery(ctx context.Context, name string) (func(context.Context, envtarget.Env, string) (string, string, error), error) {
	var chosen *PluginSkill
	for _, ps := range s.pluginSkills(ctx) {
		if strings.TrimSpace(ps.Name) == name {
			cp := ps
			chosen = &cp
			break
		}
	}
	if chosen == nil {
		return nil, envtarget.Errorf(404, "当前已启用的插件中没有技能 %s", name)
	}
	if _, official := officialskills.GetOfficialSkill(chosen.Name); official {
		return nil, envtarget.Errorf(409, "插件技能名称 %s 与星序官方技能冲突", chosen.Name)
	}
	return func(ctx context.Context, dest envtarget.Env, agent string) (string, string, error) {
		if err := s.prepareDispatchedCLI(ctx, dest, agent); err != nil {
			return "", "", err
		}
		p, err := dest.Paths(ctx)
		if err != nil {
			return "", "", err
		}
		home := skillHome(p, agent)
		if home == "" {
			return "", "", envtarget.Errorf(422, "尚未接入此 Agent 的技能目录：%s", agent)
		}
		defer s.lock(dest.Target().ID + "|skills-dispatch|" + home + "/skills")()
		if supportsPluginPack(agent) {
			if hasUnmanagedLooseSkillDir(ctx, dest, home, chosen.Name) {
				return "", "", envtarget.Errorf(409, "目标技能为用户文件或已修改，拒绝覆盖：%s", chosen.Name)
			}
			callerRaw, cErr := dest.Read(ctx, path.Join(home, agentskill.CallerFile))
			if cErr != nil {
				return "", "", envtarget.Errorf(422, "目标 %s 尚未配置会话 CLI 身份绑定，请先在该 Agent 配置星序会话 CLI", agent)
			}
			binName, binary, err := verifiedDestinationCLI(ctx, dest, home, agent)
			if err != nil {
				if errors.Is(err, errOfficialCLIStale) {
					return "", "", envtarget.Errorf(422, "%s", err.Error())
				}
				return "", "", err
			}
			spec := []packSkillSpec{{Name: chosen.Name, PluginID: chosen.PluginID, RawContent: chosen.Content, RequiresCLI: true}}
			if _, _, _, err := syncPluginPack(ctx, dest, home, agent, callerRaw, binName, binary, spec, false, packVerifyNone); err != nil {
				return "", "", err
			}
			return path.Join(pluginPackRoot(home, agent), "skills", chosen.Name), "插件技能已安装到星序技能插件包（共享单一 aoa CLI）并回读核验", nil
		}
		folder := path.Join(home, "skills", chosen.Name)
		if err := checkOfficialTarget(ctx, dest, home, folder); err != nil {
			return "", "", err
		}
		binName, binary, err := verifiedDestinationCLI(ctx, dest, home, agent)
		if err != nil {
			if errors.Is(err, errOfficialCLIStale) {
				return "", "", envtarget.Errorf(422, "%s", err.Error())
			}
			return "", "", err
		}
		callerRaw, cErr := dest.Read(ctx, path.Join(home, agentskill.CallerFile))
		if cErr != nil {
			return "", "", envtarget.Errorf(422, "目标身份绑定在分发期间不可读")
		}
		if _, _, err := ensureSharedLooseCLI(ctx, dest, home, agent, binName, binary, payloadHash(callerRaw), packVerifyNone); err != nil {
			return "", "", err
		}
		files := map[string][]byte{"SKILL.md": renderLooseSkillMD(chosen.Content, home, binName)}
		if err := writeManagedOfficialFiles(ctx, dest, folder, agent, chosen.Name, chosen.PluginID, files); err != nil {
			return "", "", err
		}
		return folder, "插件技能已分发并关联共享 CLI（<home>/bin/aoa）；请在目标 Agent 中加载", nil
	}, nil
}

// Reuse only a CLI and caller binding already provisioned on the destination.
// No executable, caller, token or native session id is copied from the source.
func verifiedDestinationCLI(ctx context.Context, dest envtarget.Env, home, agent string) (string, []byte, error) {
	if binName, binary, ok := cachedVerifiedCLI(ctx, dest.Target().ID, agent); ok {
		return binName, binary, nil
	}
	callerPath := path.Join(home, agentskill.CallerFile)
	if err := checkOfficialTarget(ctx, dest, home, callerPath); err != nil {
		return "", nil, err
	}
	raw, err := dest.Read(ctx, callerPath)
	if err != nil {
		return "", nil, envtarget.Errorf(422, "目标 %s 尚未配置会话 CLI 身份绑定，请先在该 Agent 配置星序会话 CLI", agent)
	}
	var caller map[string]any
	if json.Unmarshal(raw, &caller) != nil || len(caller) != 4 {
		return "", nil, envtarget.Errorf(422, "目标身份绑定必须仅含四个静态字段")
	}
	for _, key := range []string{"agent_id", "connection_id", "profile_name", "runtime"} {
		v, ok := caller[key].(string)
		if !ok || v == "" || strings.ContainsAny(v, " \t\r\n") {
			return "", nil, envtarget.Errorf(422, "目标身份绑定字段无效：%s", key)
		}
	}
	if caller["runtime"] != agent {
		return "", nil, envtarget.Errorf(422, "目标身份绑定运行时与所选 Agent 不一致")
	}
	conn := dest.Target().ConnectionID
	if conn == "" {
		conn = "local"
	}
	if caller["connection_id"] != conn {
		return "", nil, envtarget.Errorf(422, "目标身份绑定与所选机器不一致")
	}
	var staleErr error
	// Prefer the unified plugin pack's single shared CLI when present.
	if packRoot := pluginPackRoot(home, agent); packRoot != "" {
		if pack, ok := readPluginPackManifest(ctx, dest, home, packRoot); ok && pack.Agent == agent && pack.CallerHash == payloadHash(raw) {
			for _, name := range supportedCLIBinaryNames {
				rel := "scripts/" + name
				if expected := pack.Files[rel]; expected != "" {
					binPath := path.Join(packRoot, rel)
					binName, binary, err := readVerifiedCLI(ctx, dest, home, binPath, name, expected)
					if err == nil {
						cacheVerifiedCLI(ctx, dest.Target().ID, agent, binName, binary, binPath)
						return binName, binary, nil
					}
					if errors.Is(err, errOfficialCLIStale) {
						if staleErr == nil {
							staleErr = err
						}
						continue
					}
					return "", nil, err
				}
			}
		}
	}
	// Prefer the single shared Agent-home CLI at <home>/bin/aoa(.exe) when present.
	if shared, ok := readSharedLooseCLIManifest(ctx, dest, home); ok && shared.Agent == agent && shared.CallerHash == payloadHash(raw) {
		binPath := path.Join(sharedLooseCLIDir(home), shared.BinName)
		binName, binary, err := readVerifiedCLI(ctx, dest, home, binPath, shared.BinName, shared.SHA256)
		if err == nil {
			cacheVerifiedCLI(ctx, dest.Target().ID, agent, binName, binary, binPath)
			return binName, binary, nil
		}
		if errors.Is(err, errOfficialCLIStale) {
			if staleErr == nil {
				staleErr = err
			}
		} else {
			return "", nil, err
		}
	}
	// Reuse a CLI already installed and verified for any official module on this
	// destination. Every module is self-contained, so a destination that deleted
	// the legacy combined directory (or only installed one module) still works.
	for _, installed := range officialskills.ListOfficialSkills() {
		module := path.Join(home, "skills", installed.Name)
		manifestPath := path.Join(module, officialManifestFile)
		if err := checkOfficialTarget(ctx, dest, home, manifestPath); err != nil {
			return "", nil, err
		}
		ownRaw, readErr := dest.Read(ctx, manifestPath)
		if readErr != nil {
			if errors.Is(readErr, envtarget.ErrNotExist) {
				continue
			}
			return "", nil, readErr
		}
		var own officialManifest
		if json.Unmarshal(ownRaw, &own) != nil || own.Owner != officialManifestOwner || own.Version != officialManifestVersion || own.Skill != installed.Name || own.Agent != agent || own.CallerHash != payloadHash(raw) {
			// An unmanaged, foreign or caller-mismatched module is not a CLI source.
			continue
		}
		for _, name := range supportedCLIBinaryNames {
			rel := "scripts/" + name
			if expected := own.Files[rel]; expected != "" {
				binPath := path.Join(module, rel)
				binName, binary, err := readVerifiedCLI(ctx, dest, home, binPath, name, expected)
				if err == nil {
					cacheVerifiedCLI(ctx, dest.Target().ID, agent, binName, binary, binPath)
					return binName, binary, nil
				}
				if errors.Is(err, errOfficialCLIStale) {
					// Hash was valid and caller matched, but the binary is older.
					// Keep searching other official modules and the legacy install
					// so a user who upgraded astrorderctl can still refresh.
					if staleErr == nil {
						staleErr = err
					}
					continue
				}
				// Tampering, read failures and OS exec errors abort immediately.
				return "", nil, err
			}
		}
	}
	legacy := path.Join(home, "skills/astrorder")
	if err := checkOfficialTarget(ctx, dest, home, path.Join(legacy, agentskill.ManifestFile)); err != nil {
		return "", nil, err
	}
	manifestRaw, err := dest.Read(ctx, path.Join(legacy, agentskill.ManifestFile))
	if err != nil {
		if errors.Is(err, envtarget.ErrNotExist) && staleErr != nil {
			return "", nil, staleErr
		}
		return "", nil, envtarget.Errorf(422, "目标尚无已验证的星序会话 CLI 安装")
	}
	var manifest agentskill.Manifest
	if json.Unmarshal(manifestRaw, &manifest) != nil || manifest.Owner != agentskill.ManifestOwner || manifest.FormatVersion != agentskill.ManifestVersion || manifest.Runtime != agent || manifest.AgentID != caller["agent_id"] || manifest.ConnectionID != caller["connection_id"] || manifest.ProfileName != caller["profile_name"] {
		return "", nil, envtarget.Errorf(422, "目标 CLI 安装清单与身份绑定不匹配")
	}
	if manifest.FileHashes[agentskill.CallerFile] != payloadHash(raw) {
		return "", nil, envtarget.Errorf(422, "目标身份绑定与安装清单哈希不匹配")
	}
	for _, name := range supportedCLIBinaryNames {
		rel := "scripts/" + name
		if expected := manifest.FileHashes[rel]; expected != "" {
			binPath := path.Join(legacy, rel)
			binName, binary, err := readVerifiedCLI(ctx, dest, home, binPath, name, expected)
			if err == nil {
				cacheVerifiedCLI(ctx, dest.Target().ID, agent, binName, binary, binPath)
				return binName, binary, nil
			}
			return "", nil, err
		}
	}
	if staleErr != nil {
		return "", nil, staleErr
	}
	return "", nil, envtarget.Errorf(422, "目标安装清单缺少 CLI")
}

func readVerifiedCLI(ctx context.Context, dest envtarget.Env, home, binaryPath, binName, expected string) (string, []byte, error) {
	if err := checkOfficialTarget(ctx, dest, home, binaryPath); err != nil {
		return "", nil, err
	}
	binary, err := dest.Read(ctx, binaryPath)
	if err != nil || payloadHash(binary) != expected {
		return "", nil, envtarget.Errorf(422, "目标 CLI 不存在或哈希校验失败")
	}
	if err := probeExecutableCLI(ctx, dest, binaryPath); err != nil {
		return "", nil, err
	}
	return binName, binary, nil
}

// verifyExecutableCLI verifies an installed CLI's on-disk SHA256 (without
// downloading the binary over SSH) and probes its required subcommands.
func verifyExecutableCLI(ctx context.Context, dest envtarget.Env, home, binaryPath, expected string) error {
	probe, err := inspectInstalledFile(ctx, dest, home, binaryPath)
	if err != nil || !probe.Exists || probe.SHA256 != expected {
		return envtarget.Errorf(422, "目标 CLI 不存在或哈希校验失败")
	}
	return probeExecutableCLI(ctx, dest, binaryPath)
}

func probeExecutableCLI(ctx context.Context, dest envtarget.Env, binaryPath string) error {
	bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	result, err := dest.Run(bounded, envtarget.Command{Name: binaryPath, Args: []string{"--help"}})
	if err != nil || result.Code != 0 {
		return envtarget.Errorf(422, "目标 CLI 无法在此机器执行")
	}
	// Answering --help is not proof that the binary implements the surfaces this
	// catalog installs. Probe the exact subcommands so an older CLI is rejected
	// instead of being distributed with documentation it cannot serve.
	for _, probe := range []struct {
		args  []string
		want  string
		label string
	}{
		{[]string{"invoke", "--help"}, "--input-file", "invoke --input-file"},
		{[]string{"browser", "eval", "--help"}, "--script-file", "browser eval --script-file"},
	} {
		probeCtx, probeCancel := context.WithTimeout(ctx, 5*time.Second)
		probeResult, probeErr := dest.Run(probeCtx, envtarget.Command{Name: binaryPath, Args: probe.args})
		probeCancel()
		if probeErr != nil || probeResult.Code != 0 || !strings.Contains(probeResult.Output(), probe.want) {
			// The binary is hash-valid and runnable but lacks a required surface.
			// This is recoverable by another module or the legacy install.
			return fmt.Errorf("%w：不支持 %s，请先升级星序会话 CLI", errOfficialCLIStale, probe.label)
		}
	}
	return nil
}

// Refuse symlink/junction destinations. Remote checks receive paths as arguments.
func checkOfficialTarget(ctx context.Context, dest envtarget.Env, home, target string) error {
	if dest.IsLocal() {
		base := filepath.Clean(filepath.FromSlash(home))
		current := filepath.Clean(filepath.FromSlash(target))
		rel, err := filepath.Rel(base, current)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return envtarget.Errorf(422, "技能路径超出目标 Agent 目录")
		}
		for {
			info, err := os.Lstat(current)
			if err == nil && info.Mode()&os.ModeSymlink != 0 {
				return envtarget.Errorf(422, "目标技能路径不允许符号链接")
			}
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			if current == base {
				break
			}
			next := filepath.Dir(current)
			if next == current {
				return envtarget.Errorf(422, "无法核验目标路径")
			}
			current = next
		}
		return nil
	}
	result, err := dest.Shell(ctx, `base=$1; p=$2; case "$p" in "$base"/*) ;; *) exit 4;; esac; while :; do [ ! -L "$p" ] || exit 5; [ "$p" != "$base" ] || break; p=$(dirname -- "$p"); [ "$p" != / ] || exit 4; done`, nil, home, target)
	if err != nil {
		return err
	}
	if result.Code != 0 {
		return envtarget.Errorf(422, "目标技能路径不可验证或包含符号链接")
	}
	return nil
}

func writeOfficialFiles(ctx context.Context, dest envtarget.Env, folder, agent, name string, files map[string][]byte, verify ...func() error) error {
	return writeManagedOfficialFiles(ctx, dest, folder, agent, name, "", files, verify...)
}

func writeManagedOfficialFiles(ctx context.Context, dest envtarget.Env, folder, agent, name, pluginID string, files map[string][]byte, verify ...func() error) error {
	home := path.Dir(path.Dir(folder))
	caller, err := dest.Read(ctx, path.Join(home, agentskill.CallerFile))
	if err != nil {
		return envtarget.Errorf(422, "目标身份绑定在分发期间不可读")
	}
	return syncManagedSkillFiles(ctx, dest, home, folder, agent, name, pluginID, caller, files, verify...)
}
