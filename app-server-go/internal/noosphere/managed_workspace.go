package noosphere

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"astrorder.dev/app-server/internal/store"
	"astrorder.dev/app-server/internal/targetfs"
)

const (
	ManagedRealmsDirName    = "noosphere-realms"
	maxManagedAgentsMDBytes = 2 << 20 // 2 MiB
)

var unsafeRealmSlugRe = regexp.MustCompile(`[^a-z0-9_-]+`)

// RealmWorkspaceStatus reports the managed per-Realm workspace directory and its AGENTS.md state.
type RealmWorkspaceStatus struct {
	RealmID          string `json:"realm_id"`
	RealmName        string `json:"realm_name"`
	Slug             string `json:"slug"`
	Workspace        string `json:"workspace"`
	ConnectionID     string `json:"connection_id,omitempty"`
	AgentsMDPath     string `json:"agents_md_path"`
	AgentsMD         string `json:"agents_md,omitempty"`
	Exists           bool   `json:"exists"`
	CreatedWorkspace bool   `json:"created_workspace,omitempty"`
	CreatedAgentsMD  bool   `json:"created_agents_md,omitempty"`
	Error            string `json:"error,omitempty"`
}

// IsManagedNoosphereWorkspace reports whether a workspace path belongs to Astrorder's
// special managed per-Realm Noosphere directory tree (hidden from ordinary project rails).
func IsManagedNoosphereWorkspace(ws string) bool {
	norm := strings.ToLower(strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(ws), "\\", "/"), "/"))
	if norm == "" {
		return false
	}
	return strings.Contains(norm, "/"+ManagedRealmsDirName+"/") ||
		strings.HasSuffix(norm, "/"+ManagedRealmsDirName)
}

// SafeRealmFolderSlug returns a clean, filesystem-safe folder name for a Noosphere Realm.
func SafeRealmFolderSlug(realm Realm) string {
	raw := strings.ToLower(strings.TrimSpace(realm.Slug))
	if raw == "" {
		raw = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(realm.ID), "realm_"))
	}
	raw = unsafeRealmSlugRe.ReplaceAllString(raw, "-")
	raw = strings.Trim(raw, "-_")
	if raw == "" || raw == "." || raw == ".." {
		raw = "default"
	}
	if len(raw) > 48 {
		raw = raw[:48]
	}
	return raw
}

func isRemoteConnectionID(connID string) bool {
	cid := strings.TrimSpace(connID)
	return cid != "" && !strings.EqualFold(cid, targetfs.LocalConnectionID)
}

// ResolvePreferredNoosphereTarget inspects concierge:settings (when present) to infer the
// user's active Noosphere execution environment (connection_id and hint workspace).
func ResolvePreferredNoosphereTarget(ctx context.Context, st *store.Store) (connectionID string, hintWorkspace string) {
	if st == nil {
		return "", ""
	}
	pref, err := st.GetPreference(ctx, "concierge:settings")
	if err != nil || !pref.Exists || pref.Value == nil {
		return "", ""
	}
	m, ok := pref.Value.(map[string]any)
	if !ok {
		return "", ""
	}
	connID, _ := m["bound_connection_id"].(string)
	ws, _ := m["bound_workspace"].(string)
	agentID, _ := m["bound_agent_id"].(string)
	connID = strings.TrimSpace(connID)
	ws = strings.TrimSpace(ws)
	if connID == "" && strings.TrimSpace(agentID) != "" {
		if a, aErr := st.GetAgent(ctx, strings.TrimSpace(agentID)); aErr == nil && a != nil {
			if c, ok := a["connection_id"].(string); ok && strings.TrimSpace(c) != "" {
				connID = strings.TrimSpace(c)
			}
		}
	}
	return connID, ws
}

func extractPOSIXHomeFromPath(p string) string {
	clean := strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	if strings.HasPrefix(clean, "/root/") || clean == "/root" {
		return "/root"
	}
	for _, prefix := range []string{"/home/", "/Users/"} {
		if strings.HasPrefix(clean, prefix) {
			rest := strings.TrimPrefix(clean, prefix)
			if seg := strings.SplitN(rest, "/", 2)[0]; seg != "" && seg != "." && seg != ".." {
				return prefix + seg
			}
		}
	}
	return ""
}

// ResolveManagedNoosphereRoot computes the unified parent folder holding all per-Realm subfolders:
//   - Remote SSH / WSL targets: <remote_home>/.astrorder/noosphere-realms (POSIX)
//   - Local host targets:       <dataDir>/noosphere-realms (native OS path)
func ResolveManagedNoosphereRoot(ctx context.Context, st *store.Store, dataDir, connectionID, hintWorkspace string) (managedRoot string, baseHome string, isPOSIX bool) {
	cid := strings.TrimSpace(connectionID)
	if isRemoteConnectionID(cid) {
		home := extractPOSIXHomeFromPath(hintWorkspace)
		if home == "" && st != nil && !strings.HasPrefix(cid, "wsl:") {
			if conn, err := st.GetSSHConnection(ctx, cid); err == nil && conn != nil {
				settings, ok := conn["settings"].(map[string]any)
				if !ok {
					settings = conn
				}
				if ws, _ := settings["workspace"].(string); ws != "" {
					home = extractPOSIXHomeFromPath(ws)
				}
				if home == "" {
					user, _ := settings["user"].(string)
					user = strings.TrimSpace(user)
					remoteOS, _ := settings["remote_os"].(string)
					if user == "root" {
						home = "/root"
					} else if user != "" {
						if strings.EqualFold(strings.TrimSpace(remoteOS), "darwin") {
							home = "/Users/" + user
						} else {
							home = "/home/" + user
						}
					}
				}
			}
		}
		if home == "" && st != nil {
			home = inferPOSIXHomeFromStore(ctx, st, cid)
		}
		if home == "" {
			slog.Warn("noosphere managed workspace falling back to /tmp because remote POSIX home could not be inferred",
				"connection_id", cid, "hint_workspace", hintWorkspace)
			home = "/tmp"
		}
		return path.Join(home, ".astrorder", ManagedRealmsDirName), home, true
	}

	base := strings.TrimSpace(dataDir)
	if base == "" {
		if cfgDir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
			base = filepath.Join(cfgDir, "Astrorder", "data")
		} else {
			base = filepath.Join(os.TempDir(), "astrorder-data")
		}
	}
	return filepath.Join(base, ManagedRealmsDirName), base, false
}

// inferPOSIXHomeFromStore attempts to infer a remote/WSL connection's POSIX home directory
// from existing Astrorder projects and sessions before falling back to /tmp.
func inferPOSIXHomeFromStore(ctx context.Context, st *store.Store, connectionID string) string {
	if st == nil {
		return ""
	}
	cid := strings.TrimSpace(connectionID)
	isWSL := strings.HasPrefix(strings.ToLower(cid), "wsl:")

	checkRows := func(rows []map[string]any, matchConnOnly bool) string {
		for _, row := range rows {
			ws, _ := row["workspace"].(string)
			if strings.TrimSpace(ws) == "" {
				continue
			}
			rowConn, _ := row["connection_id"].(string)
			if matchConnOnly && !strings.EqualFold(strings.TrimSpace(rowConn), cid) {
				continue
			}
			if home := extractPOSIXHomeFromPath(ws); home != "" {
				return home
			}
		}
		return ""
	}

	projects, _ := st.ListProjects(ctx)
	if h := checkRows(projects, true); h != "" {
		return h
	}
	sessions, _ := st.ListSessions(ctx, "")
	if h := checkRows(sessions, true); h != "" {
		return h
	}
	if isWSL {
		if h := checkRows(projects, false); h != "" {
			return h
		}
		if h := checkRows(sessions, false); h != "" {
			return h
		}
	}
	return ""
}

// RenderDefaultRealmAgentsMD generates a clean, domain-tailored, generic AGENTS.md guide
// for a managed Noosphere Realm workspace (never containing hardcoded personal facts).
func RenderDefaultRealmAgentsMD(realm Realm, allRealms []Realm) string {
	domain := realmDomainKind(&realm, realm.ID)
	var b strings.Builder

	b.WriteString(fmt.Sprintf("# 识海「%s」指引\n\n", realm.Name))
	b.WriteString("> 本空间由星序 **识海（Noosphere）** 自动维护，专用于「" + realm.Name + "」域的长期记忆与协作（归属域：`" + realm.ID + "`）。\n")
	if strings.TrimSpace(realm.Subtitle) != "" {
		b.WriteString("> 定位：" + strings.TrimSpace(realm.Subtitle) + "\n")
	}
	if strings.TrimSpace(realm.Description) != "" {
		b.WriteString("> 说明：" + strings.TrimSpace(realm.Description) + "\n")
	}
	b.WriteString("\n---\n\n")

	b.WriteString("## 一、角色气质与沟通风格\n\n")
	switch domain {
	case "life":
		b.WriteString("- **角色定位**：你是温暖自然的生活伙伴，不是严肃的职场汇报助手。\n")
		b.WriteString("- **沟通口吻**：松弛、贴心、直白自然，像熟悉生活细节的老友；避免管理汇报口吻、官僚套话和生硬分点。\n")
		b.WriteString("- **主动关怀**：结合本域已记住的常住地、家人、健康、作息、饮食忌口与个人偏好，主动给出贴合实际的建议，并在规划出行或聚会时留意跨工作域的时间冲突。\n")
	case "invest":
		b.WriteString("- **角色定位**：你是冷静理性的投资复盘与风控参谋。\n")
		b.WriteString("- **沟通口吻**：重纪律、仓位上限、赔率结构、止损红线与反向证伪，客观呈现风险与假设，绝不迎合短期情绪追涨杀跌。\n")
		b.WriteString("- **铁律边界**：仅提供研究复盘、风险核对与纪律校准，**严禁**代发任何实盘交易指令或自动下单操作。\n")
	case "work":
		b.WriteString("- **角色定位**：你是清晰务实的职业协作者与决策参谋。\n")
		b.WriteString("- **沟通口吻**：结论先行、边界清晰、风险前置，区分必须守住的底线与可务实推进的落地项，杜绝空洞套话。\n")
		b.WriteString("- **统筹视野**：兼顾项目干系人、未闭环承诺与跨生活域的时间冲突提醒。\n")
	default:
		b.WriteString(fmt.Sprintf("- **角色定位**：你是围绕「%s」域目标服务的长期专属协作者。\n", realm.Name))
		b.WriteString("- **沟通口吻**：清晰、克制、务实，尊重本域沉淀的原则与事实脉络。\n")
	}
	b.WriteString("\n")

	b.WriteString("## 二、四条核心行为准则\n\n")
	b.WriteString("1. **对外表达零技术露底**：面向用户回复时保持自然简洁，**严禁**提及内部 ID（如 `ent_xxx`、`mem_xxx`、`realm_xxx`）、配置字段（如 `auto_inject_capsule`）、沙盒机制（如 `BypassSandbox`）或 CLI 命令行语法；记住新信息后，只需自然告知“已记入识海”。\n")
	b.WriteString(fmt.Sprintf("2. **静默主动召回**：涉及人、地点、偏好、历史决定、标的或日程安排前，先静默检索本域上下文（`mind capsule --realm %s --query \"<关键词>\"` 或 `mind entities get`），直接基于已知记忆给出贴心、连贯的回应。\n", realm.ID))
	b.WriteString(fmt.Sprintf("3. **完整结构化沉淀**：所有写入默认归属当前域（`--realm %s`），按信息类型结构化落库——日程与时间占用、偏好/重要事实、实体与关系、长期原则、事实纠偏与正式决策留痕各自归位，切勿仅靠自然语言敷衍。\n", realm.ID))
	b.WriteString(fmt.Sprintf("4. **安全跨域防冲突**：涉及日程安排、周末出行、加班或全局待办冲突时，只调用隐私安全的日程雷达 `astrorder-agent mind schedule --realm %s` 与 `astrorder-agent todos list --status open` 核对时间冲突；**严禁**不带 `--realm` 参数直接调用 `mind overview`，防止跨域泄露高敏正文。\n\n", realm.ID))

	var peerNames []string
	for _, r := range allRealms {
		if r.Archived || r.ID == realm.ID {
			continue
		}
		peerNames = append(peerNames, fmt.Sprintf("%s（`%s`）", r.Name, r.ID))
	}
	b.WriteString("## 三、域间隔离与隐私守卫\n\n")
	b.WriteString("- 写入默认严格隔离在当前域")
	if len(peerNames) > 0 {
		b.WriteString("（同属识海的其他域：" + strings.Join(peerNames, "、") + "）")
	}
	b.WriteString("，绝不将其他域的高敏正文串写到本域。\n")
	if realm.Sensitivity == "high" {
		b.WriteString("- 本域为**高敏感域**，严禁将本域隐私正文同步到其他低敏域或外部无关项目。\n")
	}
	b.WriteString("\n")

	b.WriteString("## 四、识海工具调用参考（内部执行，不向用户复述）\n\n")
	b.WriteString("- 本会话已接入星序「识海」持久化长期记忆系统（通过 `astrorder-sessions` 技能调用 `astrorder-agent`），**切勿回复“当前会话没有长期记忆权限”**。\n")
	b.WriteString("- **沙盒重试**：`astrorder-agent` 需读取技能目录旁的 `.token` 并连接本机服务；若受限沙盒返回 `Missing Astrorder agent token` 或网络被阻断，请直接以 `BypassSandbox: true` 重试。\n")
	b.WriteString(fmt.Sprintf("- **静默召回本域记忆**：`astrorder-agent mind capsule --realm %s --query \"<关键词>\"` ｜ `astrorder-agent mind entities get --realm %s --name \"<名称>\"`\n", realm.ID, realm.ID))
	b.WriteString(fmt.Sprintf("- **记录偏好 / 事实 / 里程碑**：`astrorder-agent mind capture --realm %s --kind preference --title \"<简短标题>\" --content \"<具体内容>\" --pinned`\n", realm.ID))
	b.WriteString(fmt.Sprintf("- **记录日程 / 时间占用**：`astrorder-agent mind capture --realm %s --kind event --date YYYY-MM-DD --time-range \"09:00-18:00\" --time-blocking --title \"<标题>\" --content \"<说明>\"`\n", realm.ID))
	b.WriteString(fmt.Sprintf("- **事实更新纠偏**：`astrorder-agent mind capture --realm %s --kind note --title \"<新事实>\" --content \"<说明>\" --supersedes \"<旧ID或ref>\"`\n", realm.ID))
	b.WriteString(fmt.Sprintf("- **沉淀实体与关系**：`astrorder-agent mind entities upsert --realm %s --kind person --name \"<名称>\" --summary \"<摘要>\"` ｜ `astrorder-agent mind relations upsert --realm %s --from \"<实体A>\" --to \"<实体B>\" --rel <关系>`\n", realm.ID, realm.ID))
	b.WriteString(fmt.Sprintf("- **沉淀长期原则 / 正式决策**：`astrorder-agent mind principles upsert --realm %s --category heuristic --title \"<标题>\" --statement \"<规则>\"` ｜ `astrorder-agent mind decisions log --realm %s --title \"<标题>\" --verdict \"<结论>\" --review-days 14`\n", realm.ID, realm.ID))
	b.WriteString(fmt.Sprintf("- **安全跨域查日程冲突**：`astrorder-agent mind schedule --realm %s --days 14` ｜ `astrorder-agent todos list --status open`\n", realm.ID))

	return b.String()
}

func joinManagedPath(isPOSIX bool, base string, elems ...string) string {
	if isPOSIX {
		parts := append([]string{strings.ReplaceAll(base, "\\", "/")}, elems...)
		return path.Join(parts...)
	}
	parts := append([]string{base}, elems...)
	return filepath.Join(parts...)
}

func ensureTargetFSPath(ctx context.Context, fs targetfs.FileSystem, isPOSIX bool, baseDir string, segments ...string) (string, bool, error) {
	current := baseDir
	createdAny := false
	for _, seg := range segments {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		nextPath := joinManagedPath(isPOSIX, current, seg)
		if info, err := fs.Stat(ctx, nextPath); err == nil && info.IsDir {
			current = nextPath
			continue
		}
		if _, err := fs.Mkdir(ctx, targetfs.MkdirRequest{Parent: current, Name: seg}); err != nil {
			if info, statErr := fs.Stat(ctx, nextPath); statErr == nil && info.IsDir {
				current = nextPath
				continue
			}
			return "", createdAny, fmt.Errorf("mkdir %s: %w", nextPath, err)
		}
		createdAny = true
		current = nextPath
	}
	return current, createdAny, nil
}

func readTextFromTargetFS(ctx context.Context, fs targetfs.FileSystem, filePath string) (string, bool, error) {
	res, err := fs.Read(ctx, filePath)
	if err != nil {
		var tErr *targetfs.Error
		if errors.As(err, &tErr) && (tErr.Status == http.StatusNotFound || tErr.Code == "not_found") {
			return "", false, nil
		}
		low := strings.ToLower(err.Error())
		if strings.Contains(low, "no such file") || strings.Contains(low, "not found") || strings.Contains(low, "cannot find") {
			return "", false, nil
		}
		return "", false, err
	}
	defer res.Reader.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Reader, maxManagedAgentsMDBytes))
	if err != nil {
		return "", false, err
	}
	return string(raw), true, nil
}

// EnsureRealmWorkspace ensures a Realm's managed directory and AGENTS.md exist (auto-rebuilding
// either if missing while preserving any existing customized AGENTS.md unless forceRebuildAgentsMD is true).
func (r *Repository) EnsureRealmWorkspace(
	ctx context.Context,
	realmRef string,
	connectionID string,
	hintWorkspace string,
	forceRebuildAgentsMD bool,
) (RealmWorkspaceStatus, error) {
	if r == nil || r.store == nil {
		return RealmWorkspaceStatus{}, errors.New("noosphere repository is not configured")
	}
	allRealms, err := r.ListRealms(ctx)
	if err != nil {
		return RealmWorkspaceStatus{}, err
	}
	resolvedID := r.ResolveRealmID(ctx, realmRef)
	var target *Realm
	for i := range allRealms {
		if allRealms[i].ID == resolvedID || strings.EqualFold(allRealms[i].Slug, strings.TrimSpace(realmRef)) {
			cp := allRealms[i]
			target = &cp
			break
		}
	}
	if target == nil {
		return RealmWorkspaceStatus{}, ErrNotFound
	}

	prefConn, prefHint := ResolvePreferredNoosphereTarget(ctx, r.store)
	effectiveConn := strings.TrimSpace(connectionID)
	if effectiveConn == "" {
		effectiveConn = strings.TrimSpace(target.ManagedConnectionID)
	}
	if effectiveConn == "" {
		effectiveConn = prefConn
	}
	effectiveHint := strings.TrimSpace(hintWorkspace)
	if effectiveHint == "" {
		effectiveHint = strings.TrimSpace(target.ManagedWorkspace)
	}
	if effectiveHint == "" {
		effectiveHint = prefHint
	}

	resolver, dataDir := r.workspaceRuntime()
	managedRoot, baseHome, isPOSIX := ResolveManagedNoosphereRoot(ctx, r.store, dataDir, effectiveConn, effectiveHint)
	slug := SafeRealmFolderSlug(*target)
	realmWS := joinManagedPath(isPOSIX, managedRoot, slug)
	agentsPath := joinManagedPath(isPOSIX, realmWS, "AGENTS.md")

	status := RealmWorkspaceStatus{
		RealmID:      target.ID,
		RealmName:    target.Name,
		Slug:         slug,
		Workspace:    realmWS,
		ConnectionID: effectiveConn,
		AgentsMDPath: agentsPath,
	}

	if isRemoteConnectionID(effectiveConn) {
		if resolver == nil {
			return status, errors.New("filesystem resolver is unavailable for remote managed workspace")
		}
		resolved, rErr := resolver.Resolve(ctx, targetfs.ResolveRequest{
			Workspace:    baseHome,
			ConnectionID: effectiveConn,
			ExtraRoots:   []string{managedRoot, realmWS},
		})
		if rErr != nil {
			status.Error = rErr.Error()
			return status, rErr
		}
		// Compute relative segments from baseHome -> realmWS (".astrorder", "noosphere-realms", slug)
		var segs []string
		if strings.HasPrefix(realmWS, strings.TrimRight(baseHome, "/")+"/") {
			rel := strings.TrimPrefix(realmWS, strings.TrimRight(baseHome, "/")+"/")
			for _, part := range strings.Split(rel, "/") {
				if part != "" {
					segs = append(segs, part)
				}
			}
		} else {
			segs = []string{".astrorder", ManagedRealmsDirName, slug}
		}
		_, createdDir, mkErr := ensureTargetFSPath(ctx, resolved.FileSystem, true, baseHome, segs...)
		if mkErr != nil {
			status.Error = mkErr.Error()
			return status, mkErr
		}
		status.CreatedWorkspace = createdDir
		status.Exists = true

		existingMD, hasMD, rdErr := readTextFromTargetFS(ctx, resolved.FileSystem, agentsPath)
		if rdErr != nil {
			status.Error = rdErr.Error()
			return status, rdErr
		}
		if !hasMD || strings.TrimSpace(existingMD) == "" || forceRebuildAgentsMD {
			generated := RenderDefaultRealmAgentsMD(*target, allRealms)
			if _, wErr := resolved.FileSystem.WriteAtomic(ctx, agentsPath, bytes.NewReader([]byte(generated)), 0o644); wErr != nil {
				status.Error = wErr.Error()
				return status, wErr
			}
			status.AgentsMD = generated
			status.CreatedAgentsMD = true
		} else {
			status.AgentsMD = existingMD
		}
	} else {
		if resolver == nil && strings.TrimSpace(dataDir) == "" {
			return status, errors.New("local workspace runtime dataDir is not configured")
		}
		// Local host filesystem (direct os.MkdirAll + atomic temp write)
		if _, statErr := os.Stat(realmWS); os.IsNotExist(statErr) {
			status.CreatedWorkspace = true
		}
		if err := os.MkdirAll(realmWS, 0o755); err != nil {
			status.Error = err.Error()
			return status, err
		}
		status.Exists = true

		raw, rdErr := os.ReadFile(agentsPath)
		if rdErr != nil || strings.TrimSpace(string(raw)) == "" || forceRebuildAgentsMD {
			generated := RenderDefaultRealmAgentsMD(*target, allRealms)
			if err := os.WriteFile(agentsPath, []byte(generated), 0o644); err != nil {
				status.Error = err.Error()
				return status, err
			}
			status.AgentsMD = generated
			status.CreatedAgentsMD = true
		} else {
			status.AgentsMD = string(raw)
		}
	}

	// Persist managed workspace metadata back onto the Realm record when changed.
	if target.ManagedWorkspace != realmWS || target.ManagedConnectionID != effectiveConn {
		_ = r.updateRealmManagedWorkspace(ctx, target.ID, realmWS, effectiveConn)
	}
	return status, nil
}

func (r *Repository) updateRealmManagedWorkspace(ctx context.Context, realmID, workspace, connectionID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	list, _, err := loadJSONPref[[]Realm](ctx, r.store, PrefRealms)
	if err != nil {
		return err
	}
	changed := false
	for i := range list {
		if list[i].ID == realmID {
			if list[i].ManagedWorkspace != workspace || list[i].ManagedConnectionID != connectionID {
				list[i].ManagedWorkspace = workspace
				list[i].ManagedConnectionID = connectionID
				list[i].UpdatedAt = r.nowRFC3339()
				changed = true
			}
			break
		}
	}
	if !changed {
		return nil
	}
	return saveJSONPref(ctx, r.store, PrefRealms, list)
}

// EnsureAllRealmWorkspaces provisions or auto-rebuilds managed folders & AGENTS.md for every active Realm.
func (r *Repository) EnsureAllRealmWorkspaces(ctx context.Context, connectionID, hintWorkspace string) ([]RealmWorkspaceStatus, error) {
	realms, err := r.ListRealms(ctx)
	if err != nil {
		return nil, err
	}
	results := make([]RealmWorkspaceStatus, 0, len(realms))
	for _, rm := range realms {
		if rm.Archived {
			continue
		}
		st, eErr := r.EnsureRealmWorkspace(ctx, rm.ID, connectionID, hintWorkspace, false)
		if eErr != nil && st.Error == "" {
			st.Error = eErr.Error()
		}
		results = append(results, st)
	}
	return results, nil
}

// SaveRealmAgentsMD updates (or regenerates when rebuild=true) a Realm's managed AGENTS.md file.
func (r *Repository) SaveRealmAgentsMD(ctx context.Context, realmRef, connectionID, hintWorkspace, content string, rebuild bool) (RealmWorkspaceStatus, error) {
	if rebuild {
		return r.EnsureRealmWorkspace(ctx, realmRef, connectionID, hintWorkspace, true)
	}
	status, err := r.EnsureRealmWorkspace(ctx, realmRef, connectionID, hintWorkspace, false)
	if err != nil {
		return status, err
	}
	clean := strings.TrimSpace(content)
	if clean == "" {
		return status, fmt.Errorf("%w: AGENTS.md 内容不能为空", ErrInvalidInput)
	}
	if !strings.HasSuffix(clean, "\n") {
		clean += "\n"
	}

	if isRemoteConnectionID(status.ConnectionID) {
		resolver, _ := r.workspaceRuntime()
		if resolver == nil {
			return status, errors.New("filesystem resolver is unavailable")
		}
		resolved, rErr := resolver.Resolve(ctx, targetfs.ResolveRequest{
			Workspace:    status.Workspace,
			ConnectionID: status.ConnectionID,
			ExtraRoots:   []string{status.Workspace},
		})
		if rErr != nil {
			return status, rErr
		}
		if _, wErr := resolved.FileSystem.WriteAtomic(ctx, status.AgentsMDPath, bytes.NewReader([]byte(clean)), 0o644); wErr != nil {
			return status, wErr
		}
	} else {
		if err := os.WriteFile(status.AgentsMDPath, []byte(clean), 0o644); err != nil {
			return status, err
		}
	}
	status.AgentsMD = clean
	return status, nil
}
