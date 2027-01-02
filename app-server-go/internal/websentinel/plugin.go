package websentinel

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/pluginhost"
)

//go:embed SKILL.md
var webSentinelSkillMD string

//go:embed SKILL_SCRAPE_PLAYBOOK.md
var webSentinelScrapePlaybookSkillMD string

//go:embed BOT_AGENTS.md
var webSentinelBotAgentsMD string

// Skills exports the embedded Agent skill guide whenever web-sentinel is enabled.
func (s *Service) Skills() []pluginhost.PluginSkillEntry {
	return []pluginhost.PluginSkillEntry{
		{
			PluginID:    PluginID,
			Name:        "astrorder-web-sentinel",
			DisplayName: "网页哨兵（浏览器元素变更监控）",
			Description: "管理与查询 Chrome/Edge 网页哨兵捕获的 OA 待审批变动、页面元素 Diff、登录过期提醒与快捷投喂记录。",
			Content:     webSentinelSkillMD,
		},
	}
}

// Bots declares the specialist Bot automatically injected while the web-sentinel plugin is enabled.
func (s *Service) Bots() []pluginhost.PluginBotEntry {
	return []pluginhost.PluginBotEntry{
		{
			PluginID:      PluginID,
			ID:            "plugin-bot-web-sentinel",
			Slug:          "web-sentinel",
			Name:          "网页哨兵专才",
			Description:   "内置网页哨兵专属 Bot：远程嗅探当前浏览器标签页、自动配置多页抓取、清洗脏数据、电商比价趋势追踪与 OA 待审批分诊（随网页哨兵插件启停，默认使用用户临时目录，支持自定义修改）。",
			Icon:          "radar",
			DefaultSubdir: "web-sentinel",
			Tags:          []string{"网页哨兵", "浏览器采集", "OA审批", "比价分析"},
			Presets: []pluginhost.PluginBotPreset{
				{
					ID:     "sniff-and-scrape",
					Label:  "嗅探并采集当前页",
					Prompt: "请先查看我当前连接的浏览器标签页并嗅探活动页面结构，自动配置最合适的采集方案后帮我抓取结构化数据并整理成清晰表格。",
				},
				{
					ID:     "oa-triage",
					Label:  "汇总 OA 待审批变动",
					Prompt: "请拉取网页哨兵最近捕获的 OA 待审批与变更记录，按紧急程度汇总今日新增待办与需我优先处理的事项。",
				},
				{
					ID:     "price-review",
					Label:  "查看价格趋势与史低",
					Prompt: "请查询网页哨兵当前追踪的商品价格历史与波动情况，标出触发史低或显著降价的商品并给出采购建议。",
				},
			},
			AgentsMD: webSentinelBotAgentsMD,
			Skills: []pluginhost.PluginBotSkill{
				{
					Slug:    "astrorder-web-sentinel",
					Content: webSentinelSkillMD,
				},
				{
					Slug:    "web-sentinel-scrape-playbook",
					Content: webSentinelScrapePlaybookSkillMD,
				},
			},
		},
	}
}

// Manifest declares the builtin Web Sentinel plugin metadata, UI page, and Agent capabilities.
func (s *Service) Manifest() pluginhost.Manifest {
	defaultEnabled := true
	return pluginhost.Manifest{
		SchemaVersion:  1,
		ID:             PluginID,
		Name:           "网页哨兵",
		Version:        "1.0.0",
		Category:       "workspace",
		Description:    "配套 Chrome / Edge 浏览器插件：可视化圈选任意网页元素、捕获 OA 待审批与 SPA 接口变更，自动触发星序 Agent、个人待办、灵动岛与微信/钉钉/Telegram 推送",
		Author:         "Astrorder",
		Icon:           "radar",
		DefaultEnabled: &defaultEnabled,
		Permissions: []string{
			pluginhost.PermStorageKV,
			pluginhost.PermStorageSecrets,
			pluginhost.PermAgentCapabilities,
			pluginhost.PermUISlots,
		},
		Backend: pluginhost.BackendSpec{
			Type: pluginhost.BackendTypeBuiltin,
		},
		Settings: pluginhost.SettingsSpec{
			Mode: pluginhost.SettingsModeCustomUI,
		},
		Contributes: pluginhost.ContributesSpec{
			Pages: []pluginhost.PageContribution{
				{
					ID:       "webSentinel",
					Title:    "网页哨兵",
					Path:     PagePath,
					Icon:     "radar",
					Category: "workspace",
					Order:    94,
				},
			},
			AgentCapabilities: []pluginhost.AgentCapabilityContribution{
				{
					ID:       "status",
					CLIAlias: []string{"sentinel", "status"},
					Summary:  "Inspect Web Sentinel pairing status, trigger statistics, and unpacked extension availability.",
				},
				{
					ID:       "recent_events",
					CLIAlias: []string{"sentinel", "events"},
					Summary:  "List recent webpage change events, OA approval diffs, login-expired alerts, and quick clips received from the browser extension.",
					InputSchema: map[string]any{
						"limit": "optional max number of recent events (default 20, max 200)",
					},
				},
				{
					ID:       "list_tabs",
					CLIAlias: []string{"sentinel", "tabs"},
					Summary:  "List open browser tabs reported by the user's connected Chrome/Edge Web Sentinel extension.",
				},
				{
					ID:       "list_tasks",
					CLIAlias: []string{"sentinel", "tasks"},
					Summary:  "List saved parameterized scrape tasks (with task IDs, target URLs, and runtime input parameter definitions) configured in Web Sentinel.",
				},
				{
					ID:       "sniff_tab",
					CLIAlias: []string{"sentinel", "sniff"},
					Summary:  "Ask the connected Chrome/Edge browser extension to inspect the active (or specified) tab and return detected tables, product card grids, pagination buttons, and recorded JSON APIs.",
					InputSchema: map[string]any{
						"tab_id": "optional Chrome tab ID (defaults to active tab)",
					},
				},
				{
					ID:       "remote_scrape",
					CLIAlias: []string{"sentinel", "scrape"},
					Summary:  "Remotely command the user's logged-in Chrome/Edge Web Sentinel extension to run a saved parameterized scrape task (auto-opening a fresh tab and exporting one CSV file per parameter set) or an ad-hoc AI scrape.",
					InputSchema: map[string]any{
						"goal":            "plain-language scraping goal (for ad-hoc mode when task_id/task_name is omitted)",
						"task_id":         "optional saved scrape task ID to execute directly (supports inputParams, preSteps & drawer table extraction)",
						"task_name":       "optional saved scrape task name to execute directly",
						"params":          "optional key-value map of runtime input parameters injected into preSteps / API templates (e.g. {\"account\":\"Demo Account\",\"region\":\"区域A\",\"item_id\":\"ITEM-1001\"})",
						"target_url":      "optional override URL to open for this scrape run",
						"open_new_tab":    "optional boolean (default true when task has target_url and tab_id is omitted): open a clean dedicated tab and auto-close after scraping",
						"keep_tab":        "optional boolean (default false): keep the temporary tab open after scraping finishes",
						"output_dir":      "optional directory to save this run's dedicated UTF-8 BOM CSV file (one parameter set -> one file)",
						"output_path":     "optional explicit CSV file path for this run's exported file",
						"return_all_rows": "optional boolean (default false): inline all rows instead of 50-row preview (full dataset is always saved to csv_path)",
						"timeout_sec":     "optional timeout in seconds (default 600, max 1800)",
						"tab_id":          "optional target browser tab ID (overrides open_new_tab)",
						"max_pages":       "optional max pages to paginate (default from task or 5)",
						"max_items":       "optional max rows (default from task or 200)",
						"auto_clean":      "optional boolean to run AI dirty-data column splitting after scraping",
						"track_price":     "optional boolean to also record harvested prices into historical trend tracker",
					},
				},
				{
					ID:       "price_history",
					CLIAlias: []string{"sentinel", "trends"},
					Summary:  "Query tracked product prices and historical metric trends (current price, all-time low, delta %, history points).",
					InputSchema: map[string]any{
						"query": "optional keyword filter on item title or shop",
					},
				},
				{
					ID:       "execute_action",
					CLIAlias: []string{"sentinel", "act"},
					Summary:  "Execute a configured remote action template (DOM steps or API replay) on a monitored webpage via the connected Chrome/Edge Web Sentinel extension and return the verification result and screenshot.",
					InputSchema: map[string]any{
						"rule_id":                "optional watch rule ID",
						"subtype_id":             "optional drilldown subtype profile ID",
						"item_id":                "optional target item ID",
						"item_title":             "optional target item title",
						"detail_url":             "target item detail URL to open/act upon",
						"auth_redirect_patterns": "optional auth-expiry URL redirect patterns",
						"action":                 "SentinelActionTemplate object (id, label, kind, steps or api_replay)",
						"user_input":             "optional user input / comment text for fill steps",
						"timeout_sec":            "optional timeout in seconds (default 45)",
					},
				},
			},
		},
	}
}

var (
	_ pluginhost.BuiltinPlugin        = (*Service)(nil)
	_ pluginhost.BuiltinSkillProvider = (*Service)(nil)
	_ pluginhost.BuiltinBotProvider   = (*Service)(nil)
)

// CollectSignals implements pluginhost.BuiltinPlugin.
func (s *Service) CollectSignals(_ context.Context, _ string, _ pluginhost.SignalQuery) ([]pluginhost.SignalItem, error) {
	return nil, nil
}

// InvokeCapability handles Agent capability calls (`astrorder-agent ext call web-sentinel ...`).
func (s *Service) InvokeCapability(ctx context.Context, capID string, payload map[string]any) (any, error) {
	if !s.isEnabled() {
		return nil, ErrDisabled
	}
	switch strings.TrimSpace(capID) {
	case "status":
		ov := s.Overview(ctx)
		return map[string]any{
			"plugin_enabled":   ov.PluginEnabled,
			"token_configured": ov.TokenConfigured,
			"token_preview":    ov.TokenPreview,
			"stats":            ov.Stats,
			"bridge_base_path": ov.BridgeBasePath,
		}, nil
	case "recent_events":
		limit := 20
		if raw, ok := payload["limit"]; ok {
			switch v := raw.(type) {
			case float64:
				limit = int(v)
			case int:
				limit = v
			case string:
				if parsed, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
					limit = parsed
				}
			}
		}
		events := s.ListEvents(limit)
		return map[string]any{
			"count": len(events),
			"items": events,
		}, nil

	case "list_tabs":
		online, lastSeen, cachedTabs := s.ExtensionStatus()
		if online {
			if res, err := s.DispatchRemoteCommand(ctx, "list_tabs", nil, 12*time.Second); err == nil && res.OK {
				return map[string]any{
					"online":    true,
					"last_seen": lastSeen,
					"data":      res.Data,
				}, nil
			}
		}
		return map[string]any{
			"online":    online,
			"last_seen": lastSeen,
			"tabs":      cachedTabs,
		}, nil

	case "list_tasks":
		return s.ListSavedScrapeTasks(ctx)

	case "sniff_tab":
		res, err := s.DispatchRemoteCommand(ctx, "sniff_page", payload, 25*time.Second)
		if err != nil {
			return nil, err
		}
		if !res.OK {
			return nil, errors.New(nonEmpty(res.Error, "浏览器页面嗅探失败"))
		}
		sniffURL := nonEmpty(stringField(res.Data, "page_url"), stringField(res.Data, "url"))
		sniffTitle := nonEmpty(stringField(res.Data, "page_title"), stringField(res.Data, "title"))
		sniffRed := s.newRedactor(ctx, "websentinel:sniff", sniffURL, sniffTitle, "websentinel.sniff", "page_content")
		redactedData, _ := sniffRed.Any(res.Data, sniffStructuralKeys).(map[string]any)
		sniffRed.RecordAudit(ctx, PluginID, "页面嗅探样本")
		if redactedData != nil {
			return redactedData, nil
		}
		return res.Data, nil

	case "remote_scrape":
		if outputDir, outputPath := strings.TrimSpace(stringField(payload, "output_dir")), strings.TrimSpace(stringField(payload, "output_path")); outputDir != "" || outputPath != "" {
			baseDir := s.defaultScrapeExportBaseDir(ctx)
			if _, pathErr := resolveControlledExportPath(baseDir, outputDir, outputPath, "scrape.csv", time.Now()); pathErr != nil {
				return nil, pathErr
			}
		}
		scrapeTimeout := 600 * time.Second
		if payload != nil {
			if rawSec, ok := payload["timeout_sec"]; ok {
				sec := 0
				switch v := rawSec.(type) {
				case float64:
					sec = int(v)
				case int:
					sec = v
				case string:
					if parsed, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
						sec = parsed
					}
				}
				if sec > 0 {
					if sec < 15 {
						sec = 15
					} else if sec > 1800 {
						sec = 1800
					}
					scrapeTimeout = time.Duration(sec) * time.Second
				}
			}
		}
		res, err := s.DispatchRemoteCommand(ctx, "run_scrape", payload, scrapeTimeout)
		if err != nil {
			return nil, err
		}
		if !res.OK {
			return nil, errors.New(nonEmpty(res.Error, "远程浏览器采集失败"))
		}
		if err := s.exportRemoteScrapeResult(ctx, payload, res.Data); err != nil {
			return nil, err
		}
		return res.Data, nil

	case "price_history":
		q := strings.ToLower(strings.TrimSpace(stringField(payload, "query")))
		all := s.ListTrackedSeries()
		filtered := make([]TrackedItem, 0, len(all))
		for _, it := range all {
			if q == "" || strings.Contains(strings.ToLower(it.Title), q) || strings.Contains(strings.ToLower(it.Shop), q) {
				filtered = append(filtered, it)
			}
		}
		return map[string]any{
			"count": len(filtered),
			"items": filtered,
		}, nil

	case "execute_action":
		var req RemoteActionRequest
		if payload != nil {
			if raw, err := json.Marshal(payload); err == nil {
				_ = json.Unmarshal(raw, &req)
			}
			if rawSec, ok := payload["timeout_sec"]; ok {
				switch v := rawSec.(type) {
				case float64:
					if v > 0 {
						req.Timeout = time.Duration(v * float64(time.Second))
					}
				case int:
					if v > 0 {
						req.Timeout = time.Duration(v) * time.Second
					}
				case string:
					if parsed, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && parsed > 0 {
						req.Timeout = time.Duration(parsed) * time.Second
					}
				}
			}
		}
		return s.ExecuteRemoteAction(ctx, req)

	default:
		return nil, fmt.Errorf("unknown capability: %s", capID)
	}
}

// ServeExtension handles browser-authenticated requests under /api/v1/ext/web-sentinel/*.
func (s *Service) ServeExtension(w http.ResponseWriter, r *http.Request, subpath string) {
	clean := "/" + strings.Trim(strings.TrimSpace(subpath), "/")
	switch {
	case clean == "/overview" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, s.Overview(r.Context()))
		return

	case clean == "/catalog" && r.Method == http.MethodGet:
		online, _, _ := s.ExtensionStatus()
		rules := s.ListRuleCatalog(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":               true,
			"rules":            rules,
			"extension_online": online,
			"updated_at":       s.catalogLastUpdatedAt(),
		})
		return

	case clean == "/config" && r.Method == http.MethodGet:
		cfg := s.GetSyncedConfig(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"exists": cfg != nil,
			"config": cfg,
		})
		return

	case clean == "/token/ensure" && r.Method == http.MethodPost:
		token, meta, err := s.EnsureToken(r.Context())
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"token":      token,
			"preview":    meta.Preview,
			"created_at": meta.CreatedAt,
		})
		return

	case clean == "/token/rotate" && r.Method == http.MethodPost:
		token, meta, err := s.RotateToken(r.Context())
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"token":      token,
			"preview":    meta.Preview,
			"created_at": meta.CreatedAt,
		})
		return

	case clean == "/token/reveal" && r.Method == http.MethodGet:
		token, meta, ok, err := s.RevealToken(r.Context())
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if !ok {
			writeJSON(w, http.StatusOK, map[string]any{"configured": false})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"configured": true,
			"token":      token,
			"preview":    meta.Preview,
			"created_at": meta.CreatedAt,
		})
		return

	case clean == "/token" && r.Method == http.MethodDelete:
		_ = s.RevokeToken(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return

	case clean == "/events" && r.Method == http.MethodGet:
		limit := 50
		if q := strings.TrimSpace(r.URL.Query().Get("limit")); q != "" {
			if n, err := strconv.Atoi(q); err == nil && n > 0 {
				limit = n
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": s.ListEvents(limit)})
		return

	case clean == "/events" && r.Method == http.MethodDelete:
		s.ClearEvents(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return

	case clean == "/events/test" && r.Method == http.MethodPost:
		var custom struct {
			RuleName   string `json:"rule_name"`
			CreateTodo bool   `json:"create_todo"`
			PushIM     bool   `json:"push_im"`
			IMChannel  string `json:"im_channel"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&custom)
		beforeVal := 2.0
		afterVal := 3.0
		deltaVal := 1.0
		req := IngestEventRequest{
			RuleID:    "test-oa-approval",
			RuleName:  nonEmpty(custom.RuleName, "OA 待审批测试提醒"),
			Source:    "test",
			PageURL:   "https://oa.internal.example/workflow/todo",
			PageTitle: "公司 OA · 我的待审批",
			Diff: EventDiff{
				Before:        "2 条待审批",
				After:         "3 条待审批",
				AddedItems:    []string{"【报销单 #2026-1088】张伟 提交了差旅费用报销（¥3,280）"},
				NumericBefore: &beforeVal,
				NumericAfter:  &afterVal,
				NumericDelta:  &deltaVal,
				Summary:       "新增 1 条待审批：张伟 差旅费用报销（¥3,280）",
			},
			Actions: ActionSpec{
				DynamicIsland: &DynamicIslandActionSpec{
					Enabled: true,
					Kind:    "approval_pending",
				},
			},
		}
		if custom.CreateTodo {
			req.Actions.Todo = &TodoActionSpec{
				Enabled:  true,
				Priority: "high",
				DueToday: true,
			}
		}
		if custom.PushIM {
			req.Actions.IM = &IMActionSpec{
				Enabled: true,
				Channel: custom.IMChannel,
			}
		}
		rec, err := s.IngestEvent(r.Context(), req)
		if err != nil {
			status := http.StatusInternalServerError
			if errors.Is(err, ErrDisabled) {
				status = http.StatusServiceUnavailable
			}
			writeJSONError(w, status, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "event": rec})
		return

	case clean == "/series" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"items": s.ListTrackedSeries()})
		return

	case clean == "/series" && r.Method == http.MethodDelete:
		s.ClearTrackedSeries(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return

	case strings.HasPrefix(clean, "/series/") && r.Method == http.MethodDelete:
		key := strings.TrimPrefix(clean, "/series/")
		if key != "" && !strings.Contains(key, "/") {
			s.DeleteTrackedSeries(r.Context(), key)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
			return
		}
		writeJSONError(w, http.StatusNotFound, "Not Found")
		return

	case clean == "/bot" && r.Method == http.MethodGet:
		if s.options.BotController == nil {
			writeJSONError(w, http.StatusServiceUnavailable, "Bot 服务未就绪")
			return
		}
		info, err := s.options.BotController.GetPluginBot(r.Context(), PluginID)
		if err != nil {
			writeJSONError(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"bot": info})
		return

	case clean == "/bot" && (r.Method == http.MethodPatch || r.Method == http.MethodPut || r.Method == http.MethodPost):
		if s.options.BotController == nil {
			writeJSONError(w, http.StatusServiceUnavailable, "Bot 服务未就绪")
			return
		}
		var payload struct {
			Workspace string `json:"workspace"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&payload); err != nil {
			writeJSONError(w, http.StatusBadRequest, "无效的 JSON 请求体")
			return
		}
		info, err := s.options.BotController.UpdatePluginBotWorkspace(r.Context(), PluginID, payload.Workspace, webSentinelBotAgentsMD)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "bot": info})
		return

	case clean == "/extension.zip" && r.Method == http.MethodGet:
		data, err := s.BuildExtensionZip()
		if err != nil {
			writeJSONError(w, http.StatusNotFound, err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="astrorder-web-sentinel-extension.zip"`)
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return

	default:
		writeJSONError(w, http.StatusNotFound, "Not Found")
		return
	}
}

// MatchesBridge reports whether a request path belongs to the dedicated extension bridge prefix.
func MatchesBridge(path string) bool {
	return path == BridgePrefix || strings.HasPrefix(path, BridgePrefix+"/")
}

func isAllowedExtensionOrigin(origin string) bool {
	trimmed := strings.TrimSpace(origin)
	if trimmed == "" {
		return true
	}
	lower := strings.ToLower(trimmed)
	return strings.HasPrefix(lower, "chrome-extension://") ||
		strings.HasPrefix(lower, "moz-extension://") ||
		strings.HasPrefix(lower, "extension://")
}

// ServeBridge handles dedicated browser-extension traffic under /api/v1/web-sentinel/bridge/*.
// It enforces strict extension-only CORS and constant-time pairing token verification without
// weakening Astrorder's global browser origin policy.
func (s *Service) ServeBridge(w http.ResponseWriter, r *http.Request) {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if !isAllowedExtensionOrigin(origin) {
		writeJSONError(w, http.StatusForbidden, "Origin is not allowed for web-sentinel bridge")
		return
	}
	if origin != "" {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Web-Sentinel-Token")
		w.Header().Set("Access-Control-Max-Age", "600")
		w.Header().Add("Vary", "Origin")
	}
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	if !s.isEnabled() {
		writeJSONError(w, http.StatusServiceUnavailable, "网页哨兵插件已停用")
		return
	}

	subpath := strings.TrimPrefix(r.URL.Path, BridgePrefix)
	clean := "/" + strings.Trim(strings.TrimSpace(subpath), "/")

	if clean == "/ws" && r.Method == http.MethodGet {
		s.serveBridgeWS(w, r)
		return
	}

	token := extractBridgeToken(r)
	if !s.VerifyToken(token) {
		writeJSONError(w, http.StatusUnauthorized, "配对 Token 无效或已失效，请在星序「网页哨兵」页面复制最新 Token")
		return
	}

	switch {
	case clean == "/ping" && r.Method == http.MethodGet:
		s.RecordExtensionHeartbeat(nil)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":             true,
			"plugin_id":      PluginID,
			"plugin_enabled": s.isEnabled(),
			"server_time":    time.Now().UTC().Format(time.RFC3339),
		})
		return

	case clean == "/targets" && r.Method == http.MethodGet:
		s.RecordExtensionHeartbeat(nil)
		writeJSON(w, http.StatusOK, s.ListTargets(r.Context()))
		return

	case clean == "/catalog" && r.Method == http.MethodPost:
		s.RecordExtensionHeartbeat(nil)
		var req SyncCatalogRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "无效的 JSON 请求体")
			return
		}
		if err := s.SaveRuleCatalog(r.Context(), req.Rules); err != nil {
			status := http.StatusInternalServerError
			if errors.Is(err, ErrDisabled) {
				status = http.StatusServiceUnavailable
			} else if errors.Is(err, ErrInvalid) {
				status = http.StatusBadRequest
			}
			writeJSONError(w, status, err.Error())
			return
		}
		saved := s.ListRuleCatalog(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         true,
			"count":      len(saved),
			"updated_at": s.catalogLastUpdatedAt(),
		})
		return

	case clean == "/config" && r.Method == http.MethodGet:
		s.RecordExtensionHeartbeat(nil)
		cfg := s.GetSyncedConfig(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"exists": cfg != nil,
			"config": cfg,
		})
		return

	case clean == "/config" && r.Method == http.MethodPost:
		s.RecordExtensionHeartbeat(nil)
		var req SaveSyncedConfigRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "无效的 JSON 请求体")
			return
		}
		saved, err := s.SaveSyncedConfig(r.Context(), req)
		if err != nil {
			if errors.Is(err, ErrConfigConflict) {
				writeJSON(w, http.StatusConflict, map[string]any{
					"detail":   "星序端已有更新的配置版本，请先同步合并",
					"conflict": true,
					"config":   saved,
				})
				return
			}
			status := http.StatusInternalServerError
			if errors.Is(err, ErrDisabled) {
				status = http.StatusServiceUnavailable
			} else if errors.Is(err, ErrInvalid) {
				status = http.StatusBadRequest
			}
			writeJSONError(w, status, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"config": saved,
		})
		return

	case clean == "/ai/plan" && r.Method == http.MethodPost:
		var req AIPlanRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "无效的 JSON 请求体")
			return
		}
		writeJSON(w, http.StatusOK, s.PlanWithAI(r.Context(), req))
		return

	case clean == "/ai/heal" && r.Method == http.MethodPost:
		var req AIHealRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "无效的 JSON 请求体")
			return
		}
		writeJSON(w, http.StatusOK, s.HealSelectorWithAI(r.Context(), req))
		return

	case clean == "/ai/clean" && r.Method == http.MethodPost:
		var req AICleanRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "无效的 JSON 请求体")
			return
		}
		writeJSON(w, http.StatusOK, s.CleanRowsWithAI(r.Context(), req))
		return

	case clean == "/series/ingest" && r.Method == http.MethodPost:
		var req SeriesIngestRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "无效的 JSON 请求体")
			return
		}
		writeJSON(w, http.StatusOK, s.IngestSeries(r.Context(), req))
		return

	case clean == "/commands/poll" && (r.Method == http.MethodGet || r.Method == http.MethodPost):
		bodyWaitSec := 0
		if r.Method == http.MethodPost {
			var hb struct {
				Tabs    []BrowserTabSummary `json:"tabs"`
				WaitSec int                 `json:"wait_sec"`
				Wait    int                 `json:"wait"`
			}
			if json.NewDecoder(io.LimitReader(r.Body, 256*1024)).Decode(&hb) == nil {
				if hb.Tabs != nil {
					s.RecordExtensionHeartbeat(hb.Tabs)
				}
				if hb.WaitSec > 0 {
					bodyWaitSec = hb.WaitSec
				} else if hb.Wait > 0 {
					bodyWaitSec = hb.Wait
				}
			}
		}
		waitSec := 0
		for _, param := range []string{"wait", "wait_sec"} {
			if q := strings.TrimSpace(r.URL.Query().Get(param)); q != "" {
				if n, err := strconv.Atoi(q); err == nil && n > 0 {
					waitSec = n
					break
				}
			}
		}
		if waitSec <= 0 && bodyWaitSec > 0 {
			waitSec = bodyWaitSec
		}
		if waitSec < 0 {
			waitSec = 0
		} else if waitSec > maxPollWaitSeconds {
			waitSec = maxPollWaitSeconds
		}
		cmds := s.PollCommands(r.Context(), time.Duration(waitSec)*time.Second)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "commands": cmds})
		return

	case strings.HasPrefix(clean, "/commands/") && strings.HasSuffix(clean, "/result") && r.Method == http.MethodPost:
		cmdID := strings.TrimSuffix(strings.TrimPrefix(clean, "/commands/"), "/result")
		var res RemoteCommandResult
		if err := json.NewDecoder(io.LimitReader(r.Body, maxEventBodyBytes)).Decode(&res); err != nil {
			writeJSONError(w, http.StatusBadRequest, "无效的 JSON 请求体")
			return
		}
		if res.CommandID == "" {
			res.CommandID = cmdID
		}
		if err := s.CompleteRemoteCommand(res); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return

	case clean == "/events" && r.Method == http.MethodPost:
		var req IngestEventRequest
		dec := json.NewDecoder(io.LimitReader(r.Body, maxEventBodyBytes))
		if err := dec.Decode(&req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "无效的 JSON 请求体")
			return
		}
		rec, err := s.IngestEvent(r.Context(), req)
		if err != nil {
			status := http.StatusInternalServerError
			if errors.Is(err, ErrDisabled) {
				status = http.StatusServiceUnavailable
			} else if errors.Is(err, ErrInvalid) {
				status = http.StatusBadRequest
			}
			writeJSONError(w, status, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":    true,
			"event": rec,
		})
		return

	default:
		writeJSONError(w, http.StatusNotFound, "Not Found")
		return
	}
}

func extractBridgeToken(r *http.Request) string {
	if raw := strings.TrimSpace(r.Header.Get("X-Web-Sentinel-Token")); raw != "" {
		return raw
	}
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(authHeader) >= 7 && strings.EqualFold(authHeader[:7], "Bearer ") {
		return strings.TrimSpace(authHeader[7:])
	}
	return ""
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, detail string) {
	writeJSON(w, status, map[string]any{"detail": detail})
}
