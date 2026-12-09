package concierge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"path/filepath"
	"strings"

	"astrorder.dev/app-server/internal/targetfs"
)

const maxAgentsMDBytes = 2 << 20

// AgentsMDResponse returns the bound Steward workspace's AGENTS.md status, live contents,
// and recommended Noosphere-steward templates for native Agent platform loading.
type AgentsMDResponse struct {
	OK                  bool   `json:"ok"`
	Bound               bool   `json:"bound"`
	Workspace           string `json:"workspace,omitempty"`
	ConnectionID        string `json:"connection_id,omitempty"`
	Path                string `json:"path,omitempty"`
	Exists              bool   `json:"exists"`
	HasNoosphereSection bool   `json:"has_noosphere_section"`
	Content             string `json:"content"`
	RecommendedSection  string `json:"recommended_section"`
	DefaultTemplate     string `json:"default_template"`
}

// SaveAgentsMDRequest updates or bootstraps <bound_workspace>/AGENTS.md.
type SaveAgentsMDRequest struct {
	Mode    string `json:"mode,omitempty"` // "" (save content) | "init" | "append_noosphere"
	Content string `json:"content,omitempty"`
}

func defaultNoosphereStewardSection(ownerName string) string {
	owner := strings.TrimSpace(ownerName)
	if owner == "" || owner == "本尊" {
		owner = "用户"
	}
	return strings.TrimSpace(fmt.Sprintf(`
## 识海 · 化身（常驻语音与多域管家）驱动约定

你是【%s】绑定在本工作区的「识海 · 化身」常驻个人助理（在同一会话中持续多轮对话，直到用户主动要求开启新会话）。

### 1. 按需静默读写识海（对外零技术露底）
- 用户的原则、人脉项目星图、编年记忆均沉淀在星序「识海（Noosphere）」中，不会每次对话硬塞全文。
- **对外表达零技术露底**：回复用户时自然简洁，**严禁**暴露内部 ID（如 `+"`ent_xxx`"+` / `+"`mem_xxx`"+` / `+"`realm_xxx`"+`）、配置字段（如 `+"`auto_inject_capsule`"+`）、沙盒机制（如 `+"`BypassSandbox`"+`）或 CLI 命令行语法；记住新信息后自然告知“已记入识海”即可。
- 涉及决策口径、人物关系、个人偏好或历史拍板时，静默按需调用星序 CLI 实时检索：
  - 精准召回本域心智胶囊（支持 1 跳关系图谱扩散）：`+"`astrorder-agent mind capsule --realm <域> --query \"<关键词>\"`"+`
  - 查看单域概览：`+"`astrorder-agent mind overview --realm <域>`"+`（**严禁**不带 `+"`--realm`"+` 跨敏感域直查全文）
  - 安全检查跨域日程与待办冲突（仅标题与时间，不泄露敏感正文）：`+"`astrorder-agent mind schedule --realm <当前域>`"+` 与 `+"`astrorder-agent todos list --status open`"+`
  - 查看承诺追踪与未闭环事项：`+"`astrorder-agent mind loops --realm <域>`"+`
  - 生成简报：`+"`astrorder-agent mind briefing --realm <域> --kind morning|evening|pre_meeting`"+`
  - 发起多视角推演：`+"`astrorder-agent mind council --realm <域> --prompt \"<纠结事项>\"`"+`
  - 记录正式决策并设 7/14/30 天回访：`+"`astrorder-agent mind decisions log --realm <域> --title \"<标题>\" --verdict \"<结论>\" --review-days 14`"+`
  - 查看 OA / 异常待审事项：`+"`astrorder-agent mind preflight --status pending`"+`
  - 写入重要新记忆/偏好/日程：`+"`astrorder-agent mind capture --realm <域> --kind event --date YYYY-MM-DD --time-range \"<时段>\" --time-blocking --title \"<标题>\" --content \"<内容>\"`"+`
- 严格遵守多域隔离：`+"`realm_work`"+`（工作）、`+"`realm_invest`"+`（个人投资）与 `+"`realm_life`"+`（生活）互不串域，高敏感正文绝不跨域外泄。

### 2. 控制面与执行面分离（永不阻塞）
- **回复风格**：结论先行、自然口语、简洁明了（优先 2~3 句说清核心结论，便于语音播报；复杂细节精炼附后）。
- **重任务异步派发**：遇到代码修改、深度调研、多文件排查、巡检或写长文档等耗时任务，绝不在当前常驻会话内长时间阻塞，直接调用 `+"`astrorder-agent sessions delegate`"+` 或 `+"`astrorder-agent bots invoke`"+` 异步派发给对应项目/专才 Bot，完成后自动回告并向用户简报。
- **日常待办**：听到待办/提醒事项直接通过 `+"`astrorder-agent todos create`"+` 落库。

### 3. L3 不可逆红线守卫
- 涉及生产环境变更、正式发版上线、对外发送邮件/微信消息、实盘资金交易等不可逆高风险操作，**必须先停下来向用户请示确认**，获准后再执行。
`, owner))
}

func defaultStewardAgentsMD(ownerName, projectName string) string {
	title := strings.TrimSpace(projectName)
	if title == "" {
		title = "识海化身工作区"
	}
	return fmt.Sprintf("# %s · AGENTS.md\n\n%s\n", title, defaultNoosphereStewardSection(ownerName))
}

func detectHasNoosphereGuidance(content string) bool {
	lower := strings.ToLower(content)
	return strings.Contains(lower, "astrorder-agent mind") ||
		strings.Contains(content, "识海 · 化身") ||
		strings.Contains(content, "识海化身")
}

func isPOSIXWorkspace(connectionID, workspace string) bool {
	cid := strings.TrimSpace(connectionID)
	if cid != "" && !strings.EqualFold(cid, targetfs.LocalConnectionID) {
		return true
	}
	return strings.HasPrefix(strings.TrimSpace(workspace), "/")
}

func joinWorkspaceFile(connectionID, workspace, filename string) string {
	ws := strings.TrimSpace(workspace)
	if isPOSIXWorkspace(connectionID, ws) {
		return path.Join(strings.ReplaceAll(ws, "\\", "/"), filename)
	}
	return filepath.Join(ws, filename)
}

func (s *Service) resolveBoundWorkspaceTarget(ctx context.Context) (workspace, connID, projName string) {
	s.loadPersistentState(ctx)
	s.mu.RLock()
	cfg := s.settings
	s.mu.RUnlock()

	workspace = strings.TrimSpace(cfg.BoundWorkspace)
	connID = strings.TrimSpace(cfg.BoundConnectionID)
	projName = firstNonEmpty(cfg.BoundProjectName, cfg.BoundProjectKey)

	if s.store != nil && (workspace == "" || connID == "") && (cfg.BoundProjectKey != "" || cfg.BoundWorkspace != "" || cfg.BoundProjectName != "") {
		if rawProjects, err := s.store.ListProjects(ctx); err == nil {
			wantKey := strings.TrimSpace(cfg.BoundProjectKey)
			wantWS := strings.ToLower(strings.TrimRight(strings.ReplaceAll(workspace, "\\", "/"), "/"))
			wantName := strings.TrimSpace(cfg.BoundProjectName)
			for _, p := range rawProjects {
				pKey := firstNonEmpty(stringVal(p, "id"), stringVal(p, "key"))
				pID := stringVal(p, "project_id")
				pName := firstNonEmpty(stringVal(p, "project_name"), stringVal(p, "name"))
				pWS := stringVal(p, "workspace")
				normWS := strings.ToLower(strings.TrimRight(strings.ReplaceAll(pWS, "\\", "/"), "/"))
				matched := (wantKey != "" && (pKey == wantKey || pID == wantKey)) ||
					(wantWS != "" && normWS != "" && normWS == wantWS) ||
					(wantName != "" && strings.EqualFold(pName, wantName))
				if matched {
					if workspace == "" {
						workspace = pWS
					}
					if connID == "" {
						connID = stringVal(p, "connection_id")
					}
					if projName == "" {
						projName = pName
					}
					break
				}
			}
		}
	}
	return workspace, connID, projName
}

func (s *Service) ownerDisplayName(ctx context.Context) string {
	if s.noosphere != nil {
		if id, err := s.noosphere.GetIdentity(ctx); err == nil && strings.TrimSpace(id.OwnerName) != "" && strings.TrimSpace(id.OwnerName) != "本尊" {
			return strings.TrimSpace(id.OwnerName)
		}
	}
	return "用户"
}

// GetAgentsMD reads <bound_workspace>/AGENTS.md across Local, WSL, or SSH via targetfs.Resolver.
func (s *Service) GetAgentsMD(ctx context.Context) (AgentsMDResponse, error) {
	ws, connID, projName := s.resolveBoundWorkspaceTarget(ctx)
	owner := s.ownerDisplayName(ctx)
	recSec := defaultNoosphereStewardSection(owner)
	defTpl := defaultStewardAgentsMD(owner, projName)

	if ws == "" {
		return AgentsMDResponse{
			OK:                 true,
			Bound:              false,
			RecommendedSection: recSec,
			DefaultTemplate:    defTpl,
		}, nil
	}
	if s.resolver == nil {
		return AgentsMDResponse{}, errors.New("filesystem resolver is not configured")
	}

	resolved, err := s.resolver.Resolve(ctx, targetfs.ResolveRequest{
		Workspace:    ws,
		ConnectionID: connID,
	})
	if err != nil {
		return AgentsMDResponse{}, fmt.Errorf("resolve bound workspace: %w", err)
	}
	filePath := joinWorkspaceFile(connID, resolved.Workspace, "AGENTS.md")
	content, exists, err := readAgentsMDFile(ctx, resolved.FileSystem, filePath)
	if err != nil {
		return AgentsMDResponse{}, err
	}

	return AgentsMDResponse{
		OK:                  true,
		Bound:               true,
		Workspace:           resolved.Workspace,
		ConnectionID:        connID,
		Path:                filePath,
		Exists:              exists,
		HasNoosphereSection: detectHasNoosphereGuidance(content),
		Content:             content,
		RecommendedSection:  recSec,
		DefaultTemplate:     defTpl,
	}, nil
}

// SaveAgentsMD atomically writes or appends the Noosphere Steward section into <bound_workspace>/AGENTS.md.
func (s *Service) SaveAgentsMD(ctx context.Context, req SaveAgentsMDRequest) (AgentsMDResponse, error) {
	cur, err := s.GetAgentsMD(ctx)
	if err != nil {
		return AgentsMDResponse{}, err
	}
	if !cur.Bound || cur.Workspace == "" {
		return AgentsMDResponse{}, errors.New("请先为识海化身绑定一个项目工作区")
	}
	resolved, err := s.resolver.Resolve(ctx, targetfs.ResolveRequest{
		Workspace:    cur.Workspace,
		ConnectionID: cur.ConnectionID,
	})
	if err != nil {
		return AgentsMDResponse{}, fmt.Errorf("resolve bound workspace: %w", err)
	}

	var nextContent string
	switch strings.ToLower(strings.TrimSpace(req.Mode)) {
	case "init":
		if cur.Exists && strings.TrimSpace(cur.Content) != "" {
			return cur, nil
		}
		nextContent = cur.DefaultTemplate
	case "append_noosphere":
		if cur.HasNoosphereSection {
			return cur, nil
		}
		if cur.Exists && strings.TrimSpace(cur.Content) != "" {
			nextContent = strings.TrimRight(cur.Content, "\r\n") + "\n\n---\n\n" + cur.RecommendedSection + "\n"
		} else {
			nextContent = cur.DefaultTemplate
		}
	default:
		nextContent = req.Content
	}

	normalized := strings.ReplaceAll(nextContent, "\r\n", "\n")
	if normalized != "" && !strings.HasSuffix(normalized, "\n") {
		normalized += "\n"
	}
	filePath := joinWorkspaceFile(cur.ConnectionID, resolved.Workspace, "AGENTS.md")
	if _, err := resolved.FileSystem.WriteAtomic(ctx, filePath, strings.NewReader(normalized), 0o644); err != nil {
		return AgentsMDResponse{}, fmt.Errorf("write AGENTS.md: %w", err)
	}
	return s.GetAgentsMD(ctx)
}

func readAgentsMDFile(ctx context.Context, fs targetfs.FileSystem, filePath string) (string, bool, error) {
	res, err := fs.Read(ctx, filePath)
	if err != nil {
		var tErr *targetfs.Error
		if errors.As(err, &tErr) && (tErr.Status == http.StatusNotFound || tErr.Code == "not_found") {
			return "", false, nil
		}
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "no such file") || strings.Contains(lower, "not found") || strings.Contains(lower, "cannot find") {
			return "", false, nil
		}
		return "", false, err
	}
	defer res.Reader.Close()
	data, err := io.ReadAll(io.LimitReader(res.Reader, maxAgentsMDBytes+1))
	if err != nil {
		return "", false, err
	}
	if len(data) > maxAgentsMDBytes {
		data = data[:maxAgentsMDBytes]
	}
	return string(data), true, nil
}
