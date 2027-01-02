package colab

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
var colabSkillMD string

var (
	_ pluginhost.BuiltinPlugin        = (*Service)(nil)
	_ pluginhost.BuiltinSkillProvider = (*Service)(nil)
	_ pluginhost.BuiltinLifecycle     = (*Service)(nil)
)

// Skills exports the embedded Agent skill guide whenever colab-compute is enabled.
func (s *Service) Skills() []pluginhost.PluginSkillEntry {
	return []pluginhost.PluginSkillEntry{
		{
			PluginID:    PluginID,
			Name:        "astrorder-colab-compute",
			DisplayName: "Google Colab GPU 算力调度与视频/模型托管",
			Description: "通过星序管理 Google Colab Compute Units、智能退避抢卡（G4/H100/A100/L4/T4）、自动挂载 Google Drive 模型缓存、带着 GPU 派单给专业 Bot 或执行远端推理、拉回产物、后台三层保活与多 Bot 接力复用（默认不自动释放，由用户手动止损）。",
			Content:     colabSkillMD,
		},
	}
}

// Manifest declares the builtin Google Colab Compute plugin metadata, UI slots, and Agent capabilities.
func (s *Service) Manifest() pluginhost.Manifest {
	defaultEnabled := false
	return pluginhost.Manifest{
		SchemaVersion:  1,
		ID:             PluginID,
		Name:           "Colab 算力台",
		Version:        "1.0.0",
		Category:       "runtime",
		Description:    "直连 Google Colab 官方算力池，提供免配 GCP 授权、防风控退避抢卡（G4 96GB / H100 / A100 / L4 / T4）、Google Drive 模型持久化缓存、专业 Bot 接管与防忘关释放守护",
		Author:         "Astrorder",
		Icon:           "gpu",
		DefaultEnabled: &defaultEnabled,
		Permissions: []string{
			pluginhost.PermNetworkOutbound,
			pluginhost.PermStorageKV,
			pluginhost.PermStorageSecrets,
			pluginhost.PermWorkspaceFilesRead,
			pluginhost.PermWorkspaceFilesWrite,
			pluginhost.PermAgentCapabilities,
			pluginhost.PermUISlots,
			pluginhost.PermSignalsProvide,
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
					ID:               "colabCompute",
					Title:            "Colab 算力台",
					Path:             PagePath,
					Icon:             "gpu",
					Category:         "runtime",
					Order:            92,
					HideInOfficeMode: true,
				},
			},
			UISlots: []pluginhost.UISlotContribution{
				{
					Slot:  "sidecar.welcome_menu",
					ID:    "colab-welcome-entry",
					Label: "Colab 算力台",
					Badge: "GPU",
					Icon:  "gpu",
					OnClick: &pluginhost.SlotClickAction{
						OpenPanel: PanelID,
					},
				},
			},
			SidecarPanels: []pluginhost.SidecarPanelContribution{
				{
					ID:         PanelID,
					Title:      "Colab 算力",
					BadgeLabel: "[Colab 算力]",
					TabColor:   "#4f46e5",
					MediaType:  MediaType,
					Icon:       "gpu",
				},
			},
			AgentCapabilities: []pluginhost.AgentCapabilityContribution{
				{
					ID:       "status",
					CLIAlias: []string{"colab", "status"},
					Summary:  "Check Google Colab account authorization, remaining Compute Units (CU), hourly burn rate, active GPU runtimes, and queued jobs.",
					InputSchema: map[string]any{
						"refresh": "optional boolean (default true); fetch fresh live balance & active runtimes from Google Colab",
					},
				},
				{
					ID:       "queue_job",
					CLIAlias: []string{"colab", "queue"},
					Summary:  "Enqueue an anti-abuse GPU acquisition job (e.g. G4 96GB -> H100 -> A100) with exponential backoff + jitter. Optionally execute a Python script, pull output artifacts (such as MiniMax H3 .mp4 videos) back to the workspace, auto-stop the GPU to save CU, and automatically wake this session when ready or finished.",
					InputSchema: map[string]any{
						"title":                 "optional human-readable task title",
						"template":              "optional template: minimax_h3 | small_model | custom (default minimax_h3)",
						"mode":                  "optional mode: agent_managed | script | interactive (auto-switches to script if script is provided)",
						"gpu_priority":          "optional array or comma-separated priority list of accelerators, e.g. ['G4','H100','A100'] or 'G4,A100,L4'",
						"high_mem":              "optional boolean (default true); request High-RAM shape where supported",
						"mount_drive":           "optional boolean (default true); prefer Google Drive model weight cache",
						"script":                "optional Python/IPython script to run immediately once GPU is acquired",
						"artifact_paths":        "optional array or comma-separated remote file paths to pull back into workspace (e.g. '/content/output.mp4')",
						"output_dir":            "optional workspace-relative output folder for synced artifacts (e.g. 'output')",
						"auto_stop_on_complete": "optional boolean (default false); keep GPU alive by default for multi-Bot reuse unless explicitly set true",
						"relay_protected":       "optional boolean (default true for agent_managed/interactive); blocks accidental Bot stop calls so only the user releases the GPU",
						"idle_release_minutes":  "optional integer (default 0 = disabled, keep-alive only); set > 0 to auto-unassign GPU after idle minutes",
						"off_peak_only":         "optional boolean (default false); only attempt allocation during off-peak window",
						"max_wait_minutes":      "optional integer (default 0 = unlimited patient queueing); maximum queue timeout",
						"workspace":             "optional workspace path (defaults to caller session workspace)",
						"connection_id":         "optional connection id (defaults to caller session connection)",
						"target_bot_id":         "optional specialist Bot ID/slug/name to dispatch with the live GPU and prompt once acquired",
						"agent_id":              "optional target agent id to wake (defaults to caller session)",
						"session_id":            "optional target session id to wake (defaults to caller session)",
					},
					RequiresCaller: true,
				},
				{
					ID:       "job_status",
					CLIAlias: []string{"colab", "job"},
					Summary:  "Inspect a specific Colab job's state, retry countdown, recent execution logs, and synced workspace artifact paths.",
					InputSchema: map[string]any{
						"job_id": "required job ID returned by queue_job",
					},
				},
				{
					ID:       "update_job",
					CLIAlias: []string{"colab", "update-job"},
					Summary:  "Update a queued/acquiring Colab job's parameters in place (max_wait_minutes, gpu_priority, prompt, off_peak_only, relay_protected, probe_now) without canceling it.",
					InputSchema: map[string]any{
						"job_id":               "required queued job id",
						"gpu_priority":         "optional comma-separated GPU priority chain (e.g. G4,A100)",
						"max_wait_minutes":     "optional int (0 = wait indefinitely across days)",
						"high_mem":             "optional boolean",
						"mount_drive":          "optional boolean",
						"off_peak_only":        "optional boolean",
						"relay_protected":      "optional boolean",
						"auto_stop_on_complete": "optional boolean",
						"idle_release_minutes": "optional int",
						"prompt":               "optional updated prompt",
						"probe_now":            "optional boolean; trigger an immediate probe round",
					},
				},
				{
					ID:       "cancel_job",
					CLIAlias: []string{"colab", "cancel"},
					Summary:  "Cancel a queued or running Colab job and optionally release its bound GPU runtime.",
					InputSchema: map[string]any{
						"job_id":          "required job ID",
						"release_runtime": "optional boolean (default true); also unassign the bound GPU if already allocated",
					},
				},
				{
					ID:       "exec",
					CLIAlias: []string{"colab", "exec"},
					Summary:  "Execute Python or IPython (!shell) code directly on an active Google Colab GPU runtime via Jupyter WebSocket and stream back stdout/stderr.",
					InputSchema: map[string]any{
						"endpoint":     "optional active runtime endpoint (auto-selects when exactly 1 runtime is active)",
						"code":         "required Python or IPython code to execute (prefix shell commands with !)",
						"timeout_sec":  "optional timeout in seconds (default 600)",
						"fresh_kernel": "optional boolean (default false); start a brand-new Python3 kernel instead of reusing an existing one",
					},
				},
				{
					ID:       "restart_kernel",
					CLIAlias: []string{"colab", "reset-kernel"},
					Summary:  "Interrupt, restart, or replace a wedged/busy Jupyter kernel on an active Google Colab GPU runtime without releasing the GPU VM.",
					InputSchema: map[string]any{
						"endpoint": "optional active runtime endpoint (auto-selects when 1 runtime is active)",
						"mode":     "optional: interrupt | restart | fresh (default restart; use fresh to delete wedged kernels and start a brand-new Python3 kernel)",
					},
				},
				{
					ID:       "upload",
					CLIAlias: []string{"colab", "upload"},
					Summary:  "Upload a file from the current Astrorder workspace into an active Google Colab runtime.",
					InputSchema: map[string]any{
						"endpoint":      "optional active runtime endpoint",
						"local_path":    "required workspace-relative or workspace-confined file path",
						"remote_path":   "optional destination path on Colab (defaults to /content/<filename>)",
						"workspace":     "optional workspace directory (defaults to caller session workspace)",
						"connection_id": "optional connection id",
					},
					RequiresCaller: true,
				},
				{
					ID:       "download",
					CLIAlias: []string{"colab", "download"},
					Summary:  "Download a generated artifact (e.g. .mp4 video or model weights) from an active Colab runtime into the current Astrorder workspace.",
					InputSchema: map[string]any{
						"endpoint":      "optional active runtime endpoint",
						"remote_path":   "required path inside Colab runtime (e.g. /content/h3_output.mp4)",
						"output_dir":    "optional workspace-relative directory (e.g. output)",
						"workspace":     "optional workspace directory (defaults to caller session workspace)",
						"connection_id": "optional connection id",
					},
					RequiresCaller: true,
				},
				{
					ID:       "mount_drive",
					CLIAlias: []string{"colab", "drivemount"},
					Summary:  "Mount the user's Google Drive at /content/drive and automatically redirect HuggingFace (HF_HOME), PyTorch (TORCH_HOME), ModelScope, MiniMax H3, and /content/models caches into Drive so large weights are downloaded once and reused across GPU sessions.",
					InputSchema: map[string]any{
						"endpoint":        "optional active runtime endpoint (auto-selects when 1 runtime is active)",
						"drive_cache_dir": "optional Drive cache folder (defaults to /MyDrive/astrorder-models)",
					},
				},
				{
					ID:       "confirm_drive_auth",
					CLIAlias: []string{"colab", "drive-continue"},
					Summary:  "Resume a pending first-time Google Drive mount after the user approved the browser consent URL.",
					InputSchema: map[string]any{
						"endpoint": "optional active runtime endpoint waiting for Drive consent",
					},
				},
				{
					ID:       "preauth_drive",
					CLIAlias: []string{"colab", "drive-preauth"},
					Summary:  "Pre-authorize and verify Google Drive mounting for the bound Google account. Automatically reuses an active idle runtime (never releasing it) or allocates a low-cost temporary CPU runtime (NONE, fallback T4/L4), surfaces the one-time browser consent URL if needed, verifies /content/drive cache setup, and auto-releases the temporary runtime once done.",
					InputSchema: map[string]any{
						"drive_cache_dir": "optional Drive cache folder (defaults to /MyDrive/astrorder-models)",
						"endpoint":        "optional active runtime endpoint to reuse",
						"force_new_cpu":   "optional boolean (default false); allocate a temporary CPU runtime instead of reusing an active runtime",
						"wait_sec":        "optional integer (default 15, max 30); wait up to N seconds for consent URL or immediate completion before returning",
					},
				},
				{
					ID:       "handoff",
					CLIAlias: []string{"colab", "handoff"},
					Summary:  "Hand off an already-running Colab GPU runtime to another specialist Bot or existing session (optionally restarting the remote Jupyter kernel to free VRAM while keeping Drive models intact).",
					InputSchema: map[string]any{
						"endpoint":       "optional active runtime endpoint (defaults to the only active runtime)",
						"target_bot_id":  "specialist Bot ID/slug/name to dispatch with the live GPU",
						"session_key":    "existing session key (agent_id::session_id) if handing off to an existing session",
						"session_id":     "existing session id (alternative to session_key)",
						"agent_id":       "existing agent id (with session_id)",
						"title":          "optional handoff task title",
						"prompt":         "task prompt / instructions for the next Bot or session",
						"output_dir":     "optional relative output dir (default output)",
						"reset_kernel":   "optional boolean (default true); restart remote Jupyter kernel to clear previous VRAM before handoff",
						"keep_gpu_alive": "optional boolean (default true); enable multi-Bot relay stop protection so the Bot will not release this GPU",
					},
				},
				{
					ID:       "relay_protect",
					CLIAlias: []string{"colab", "relay-protect"},
					Summary:  "Enable or disable multi-Bot relay stop protection on an active GPU runtime so Bots cannot accidentally release a shared GPU.",
					InputSchema: map[string]any{
						"endpoint":  "optional active runtime endpoint (defaults to the only active runtime)",
						"protected": "boolean (default true); when true, agent stop calls preserve this GPU",
					},
				},
				{
					ID:       "stop",
					CLIAlias: []string{"colab", "stop"},
					Summary:  "Release (unassign) one or all active Google Colab GPU runtimes to stop Compute Unit consumption. Respects multi-Bot relay protection unless force=true.",
					InputSchema: map[string]any{
						"endpoint": "optional runtime endpoint to release; omit or set all=true to release every active runtime",
						"all":      "optional boolean; when true releases all active runtimes",
						"force":    "optional boolean (default false); override multi-Bot relay protection only when explicitly instructed by the user",
					},
				},
			},
			SignalProviders: []pluginhost.SignalProviderContribution{
				{
					Kind: SignalKindComputeAlerts,
				},
			},
		},
	}
}

// ServeExtension handles authenticated HTTP requests routed under /api/v1/ext/colab-compute/*.
func (s *Service) ServeExtension(w http.ResponseWriter, r *http.Request, subpath string) {
	if !s.isPluginEnabled(r.Context()) {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusForbidden, map[string]any{
			"detail":    "插件已停用",
			"plugin_id": PluginID,
			"error":     ErrDisabled.Error(),
		})
		return
	}
	clean := "/" + strings.Trim(strings.TrimSpace(subpath), "/")
	if clean == "/" {
		writeJSONError(w, http.StatusNotFound, "Not Found")
		return
	}

	switch {
	case clean == "/status-pill" && r.Method == http.MethodGet:
		s.handleStatusPill(w, r)
		return
	case clean == "/overview" && r.Method == http.MethodGet:
		if r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true") {
			writeJSON(w, http.StatusOK, s.Refresh(r.Context()))
			return
		}
		writeJSON(w, http.StatusOK, s.Overview(r.Context()))
		return
	case clean == "/refresh" && r.Method == http.MethodPost:
		writeJSON(w, http.StatusOK, s.Refresh(r.Context()))
		return
	case clean == "/bots" && r.Method == http.MethodGet:
		items, err := s.ListBots(r.Context())
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
		return
	case clean == "/auth/url" && r.Method == http.MethodGet:
		flow, err := s.StartAuthFlow("remote")
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, flow)
		return
	case clean == "/auth/start" && r.Method == http.MethodPost:
		var req struct {
			Mode string `json:"mode"`
		}
		_ = decodeJSONBody(r, &req)
		flow, err := s.StartAuthFlow(req.Mode)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, flow)
		return
	case clean == "/auth/session" && r.Method == http.MethodGet:
		flow := s.ActiveAuthFlow()
		if flow == nil {
			writeJSON(w, http.StatusOK, map[string]any{"status": "idle"})
			return
		}
		writeJSON(w, http.StatusOK, flow)
		return
	case clean == "/auth/exchange" && r.Method == http.MethodPost:
		var req struct {
			Code string `json:"code"`
		}
		if err := decodeJSONBody(r, &req); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		report, err := s.ExchangeAuthCode(r.Context(), req.Code)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, report)
		return
	case clean == "/auth/test" && r.Method == http.MethodPost:
		writeJSON(w, http.StatusOK, s.ProbeConnectivity(r.Context()))
		return
	case clean == "/auth/disconnect" && r.Method == http.MethodPost:
		if err := s.DisconnectAccount(r.Context()); err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	case clean == "/settings" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, s.Settings())
		return
	case clean == "/settings" && (r.Method == http.MethodPut || r.Method == http.MethodPost):
		var next Settings
		if err := decodeJSONBody(r, &next); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.UpdateSettings(next))
		return
	case clean == "/jobs" && r.Method == http.MethodGet:
		ov := s.Overview(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{"items": ov.Jobs})
		return
	case clean == "/jobs" && r.Method == http.MethodPost:
		var req CreateJobRequest
		if err := decodeJSONBody(r, &req); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		job, err := s.CreateJob(r.Context(), req)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, job)
		return
	case clean == "/drive/preauth" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, s.DrivePreauthState())
		return
	case clean == "/drive/preauth" && r.Method == http.MethodPost:
		var req PreauthDriveRequest
		_ = decodeJSONBody(r, &req)
		st, err := s.StartDrivePreauth(r.Context(), req)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, st)
		return
	case clean == "/drive/preauth/cancel" && r.Method == http.MethodPost:
		writeJSON(w, http.StatusOK, s.CancelDrivePreauth())
		return
	case clean == "/runtimes/unassign-all" && r.Method == http.MethodPost:
		released, errs := s.UnassignAllRuntimes(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":       len(errs) == 0,
			"released": released,
			"errors":   errs,
		})
		return
	}

	// Dynamic paths: /jobs/{id}, /jobs/{id}/cancel, /jobs/{id}/fallback
	if strings.HasPrefix(clean, "/jobs/") {
		parts := strings.Split(strings.TrimPrefix(clean, "/jobs/"), "/")
		jobID := strings.TrimSpace(parts[0])
		if jobID == "" {
			writeJSONError(w, http.StatusNotFound, "Not Found")
			return
		}
		if len(parts) == 1 && r.Method == http.MethodGet {
			job, err := s.GetJob(jobID)
			if err != nil {
				writeServiceError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, job)
			return
		}
		if len(parts) == 1 && (r.Method == http.MethodPatch || r.Method == http.MethodPut) {
			var req UpdateJobRequest
			if err := decodeJSONBody(r, &req); err != nil {
				writeJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			job, err := s.UpdateQueuedJob(jobID, req)
			if err != nil {
				writeServiceError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, job)
			return
		}
		if len(parts) == 2 && parts[1] == "cancel" && r.Method == http.MethodPost {
			var body struct {
				ReleaseRuntime *bool `json:"release_runtime"`
			}
			_ = decodeJSONBody(r, &body)
			release := true
			if body.ReleaseRuntime != nil {
				release = *body.ReleaseRuntime
			}
			job, err := s.CancelJob(r.Context(), jobID, release)
			if err != nil {
				writeServiceError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, job)
			return
		}
		if len(parts) == 2 && parts[1] == "fallback" && r.Method == http.MethodPost {
			job, err := s.TriggerJobFallback(jobID)
			if err != nil {
				writeServiceError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, job)
			return
		}
	}

	// Dynamic paths: /runtimes/{endpoint}/unassign | /exec | /sync | /probe
	if strings.HasPrefix(clean, "/runtimes/") {
		parts := strings.Split(strings.TrimPrefix(clean, "/runtimes/"), "/")
		if len(parts) == 2 && strings.TrimSpace(parts[0]) != "" {
			ep := strings.TrimSpace(parts[0])
			action := parts[1]
			switch {
			case action == "unassign" && r.Method == http.MethodPost:
				if err := s.UnassignRuntime(r.Context(), ep); err != nil {
					writeServiceError(w, err)
					return
				}
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "endpoint": ep})
				return
			case action == "guard" && r.Method == http.MethodPost:
				var req struct {
					IdleReleaseMinutes int `json:"idle_release_minutes"`
				}
				if err := decodeJSONBody(r, &req); err != nil {
					writeJSONError(w, http.StatusBadRequest, err.Error())
					return
				}
				rt, err := s.SetRuntimeIdleGuard(ep, req.IdleReleaseMinutes)
				if err != nil {
					writeServiceError(w, err)
					return
				}
				writeJSON(w, http.StatusOK, rt)
				return
			case action == "relay-protect" && r.Method == http.MethodPost:
				var req struct {
					Protected bool `json:"protected"`
				}
				if err := decodeJSONBody(r, &req); err != nil {
					writeJSONError(w, http.StatusBadRequest, err.Error())
					return
				}
				rt, err := s.SetRuntimeRelayProtected(ep, req.Protected)
				if err != nil {
					writeServiceError(w, err)
					return
				}
				writeJSON(w, http.StatusOK, rt)
				return
			case action == "handoff" && r.Method == http.MethodPost:
				var req HandoffRuntimeRequest
				if err := decodeJSONBody(r, &req); err != nil {
					writeJSONError(w, http.StatusBadRequest, err.Error())
					return
				}
				res, err := s.HandoffRuntime(r.Context(), ep, req)
				if err != nil {
					writeServiceError(w, err)
					return
				}
				writeJSON(w, http.StatusOK, res)
				return
			case action == "exec" && r.Method == http.MethodPost:
				var req ExecRequest
				if err := decodeJSONBody(r, &req); err != nil {
					writeJSONError(w, http.StatusBadRequest, err.Error())
					return
				}
				timeout := req.TimeoutSec
				if timeout <= 0 {
					timeout = 300
				}
				res, err := s.ExecOnRuntimeWithOptions(r.Context(), ep, req.Code, timeout, req.FreshKernel, nil)
				if err != nil {
					writeServiceError(w, err)
					return
				}
				writeJSON(w, http.StatusOK, res)
				return
			case action == "reset-kernel" && r.Method == http.MethodPost:
				var req struct {
					Mode string `json:"mode"`
				}
				_ = decodeJSONBody(r, &req)
				res, err := s.ResetKernel(r.Context(), ep, req.Mode)
				if err != nil {
					writeServiceError(w, err)
					return
				}
				writeJSON(w, http.StatusOK, res)
				return
			case action == "probe" && r.Method == http.MethodPost:
				rt, err := s.resolveRuntimeWithProxy(r.Context(), ep)
				if err != nil {
					writeServiceError(w, err)
					return
				}
				tele, kid, err := s.jupyter.ProbeGPU(r.Context(), rt.ProxyURL, rt.proxyToken, rt.KernelID)
				if err != nil {
					writeServiceError(w, err)
					return
				}
				s.updateRuntimeTelemetry(rt.Endpoint, kid, tele)
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "telemetry": tele})
				return
			case action == "mount-drive" && r.Method == http.MethodPost:
				var req struct {
					DriveCacheDir string `json:"drive_cache_dir"`
				}
				_ = decodeJSONBody(r, &req)
				summary, err := s.MountDriveOnRuntime(r.Context(), ep, req.DriveCacheDir, "")
				if err != nil {
					writeServiceError(w, err)
					return
				}
				writeJSON(w, http.StatusOK, summary)
				return
			case action == "drive-auth-continue" && r.Method == http.MethodPost:
				ok := s.ConfirmDriveAuth(ep)
				writeJSON(w, http.StatusOK, map[string]any{"ok": ok, "endpoint": ep})
				return
			case action == "sync" && r.Method == http.MethodPost:
				var req struct {
					RemotePath   string `json:"remote_path"`
					Workspace    string `json:"workspace"`
					ConnectionID string `json:"connection_id"`
					SessionID    string `json:"session_id"`
					OutputDir    string `json:"output_dir"`
				}
				if err := decodeJSONBody(r, &req); err != nil {
					writeJSONError(w, http.StatusBadRequest, err.Error())
					return
				}
				synced, err := s.PullArtifactToWorkspace(r.Context(), ep, req.RemotePath, req.Workspace, req.ConnectionID, req.SessionID, req.OutputDir)
				if err != nil {
					writeServiceError(w, err)
					return
				}
				writeJSON(w, http.StatusOK, synced)
				return
			}
		}
	}

	writeJSONError(w, http.StatusNotFound, "Not Found")
}

func (s *Service) handleStatusPill(w http.ResponseWriter, r *http.Request) {
	ov := s.Overview(r.Context())
	if !ov.Account.Connected {
		writeJSON(w, http.StatusOK, pluginhost.DeclarativePillPayload{Visible: false})
		return
	}
	balanceSuffix := ""
	if ov.Quota != nil {
		balanceSuffix = fmt.Sprintf("剩 %.0f CU", ov.Quota.CurrentBalance)
	}
	if len(ov.Runtimes) > 0 {
		rt := ov.Runtimes[0]
		sub := fmt.Sprintf("%.2f CU/h", rt.ApproxCUPerHour)
		if balanceSuffix != "" {
			sub += " · " + balanceSuffix
		}
		writeJSON(w, http.StatusOK, pluginhost.DeclarativePillPayload{
			Visible:  true,
			Label:    fmt.Sprintf("Colab %s", rt.Accelerator),
			Sublabel: sub,
			Tone:     "success",
			DotColor: "#15803d",
			Pulsing:  true,
			Tooltip:  fmt.Sprintf("Colab 活跃实例 %s (%s) — 点击展开右侧监控与止损释放", rt.Accelerator, rt.Endpoint),
			Icon:     "gpu",
			PanelParams: map[string]any{
				"endpoint": rt.Endpoint,
			},
		})
		return
	}
	if ov.ActiveQueued > 0 {
		writeJSON(w, http.StatusOK, pluginhost.DeclarativePillPayload{
			Visible:  true,
			Label:    fmt.Sprintf("Colab 抢卡中 (%d)", ov.ActiveQueued),
			Sublabel: balanceSuffix,
			Tone:     "warning",
			DotColor: "#b45309",
			Pulsing:  true,
			Tooltip:  "Colab GPU 正在温和退避排队抢卡中 — 点击查看队列与实时状态",
			Icon:     "gpu",
		})
		return
	}
	writeJSON(w, http.StatusOK, pluginhost.DeclarativePillPayload{
		Visible:  true,
		Label:    "Colab 待机",
		Sublabel: balanceSuffix,
		Tone:     "muted",
		DotColor: "#4f46e5",
		Tooltip:  "Google Colab 已连接（0 台运行中）— 点击打开算力面板",
		Icon:     "gpu",
	})
}

// InvokeCapability executes an Agent capability call via astrorder-agent.
func (s *Service) InvokeCapability(ctx context.Context, capID string, payload map[string]any) (any, error) {
	if !s.isPluginEnabled(ctx) {
		return nil, ErrDisabled
	}
	switch strings.TrimSpace(capID) {
	case "status":
		if parseBool(payload["refresh"], true) {
			return s.Refresh(ctx), nil
		}
		return s.Overview(ctx), nil

	case "queue_job":
		req := CreateJobRequest{
			Title:         parseString(payload, "title"),
			Mode:          parseString(payload, "mode"),
			Template:      parseString(payload, "template"),
			GPUPriority:   parseStringSlice(payload["gpu_priority"]),
			HighMem:       parseOptionalBool(payload["high_mem"]),
			MountDrive:    parseOptionalBool(payload["mount_drive"]),
			DriveCacheDir: parseString(payload, "drive_cache_dir"),
			Prompt:        parseString(payload, "prompt"),
			Script:        parseString(payload, "script"),
			ArtifactPaths: parseStringSlice(payload["artifact_paths"]),
			OutputDir:     parseString(payload, "output_dir"),
			Workspace:     parseString(payload, "workspace"),
			ConnectionID:  parseString(payload, "connection_id"),
			TargetBotID:   parseString(payload, "target_bot_id"),
			AgentID:       parseString(payload, "agent_id"),
			SessionID:     parseString(payload, "session_id"),
			SessionKey:    parseString(payload, "session_key"),
			MaxWaitMinutes:     parseOptionalInt(payload["max_wait_minutes"]),
			OffPeakOnly:        parseOptionalBool(payload["off_peak_only"]),
			AutoStopOnComplete: parseOptionalBool(payload["auto_stop_on_complete"]),
			RelayProtected:     parseOptionalBool(payload["relay_protected"]),
			IdleReleaseMinutes: parseOptionalInt(payload["idle_release_minutes"]),
			NotifySession:      parseOptionalBool(payload["notify_session"]),
		}
		return s.CreateJob(ctx, req)

	case "job_status":
		jobID := parseString(payload, "job_id")
		if jobID == "" {
			return nil, fmt.Errorf("%w: job_id is required", ErrInvalid)
		}
		return s.GetJob(jobID)

	case "update_job":
		req := UpdateJobRequest{
			GPUPriority:        parseStringSlice(payload["gpu_priority"]),
			HighMem:            parseOptionalBool(payload["high_mem"]),
			MountDrive:         parseOptionalBool(payload["mount_drive"]),
			MaxWaitMinutes:     parseOptionalInt(payload["max_wait_minutes"]),
			OffPeakOnly:        parseOptionalBool(payload["off_peak_only"]),
			AutoStopOnComplete: parseOptionalBool(payload["auto_stop_on_complete"]),
			RelayProtected:     parseOptionalBool(payload["relay_protected"]),
			IdleReleaseMinutes: parseOptionalInt(payload["idle_release_minutes"]),
			ProbeNow:           parseOptionalBool(payload["probe_now"]),
		}
		if rawTitle, ok := payload["title"]; ok {
			if sVal, ok := rawTitle.(string); ok {
				req.Title = &sVal
			}
		}
		if rawPrompt, ok := payload["prompt"]; ok {
			if sVal, ok := rawPrompt.(string); ok {
				req.Prompt = &sVal
			}
		}
		return s.UpdateQueuedJob(parseString(payload, "job_id"), req)

	case "cancel_job":
		jobID := parseString(payload, "job_id")
		if jobID == "" {
			return nil, fmt.Errorf("%w: job_id is required", ErrInvalid)
		}
		release := parseBool(payload["release_runtime"], true)
		return s.CancelJob(ctx, jobID, release)

	case "exec":
		endpoint := parseString(payload, "endpoint")
		code := parseString(payload, "code")
		timeoutSec := parseInt(payload["timeout_sec"], 600)
		freshKernel := parseBool(payload["fresh_kernel"], false)
		return s.ExecOnRuntimeWithOptions(ctx, endpoint, code, timeoutSec, freshKernel, nil)

	case "restart_kernel":
		return s.ResetKernel(ctx, parseString(payload, "endpoint"), parseString(payload, "mode"))

	case "upload":
		return s.UploadWorkspaceFile(
			ctx,
			parseString(payload, "endpoint"),
			parseString(payload, "workspace"),
			parseString(payload, "connection_id"),
			parseString(payload, "session_id"),
			parseString(payload, "local_path"),
			parseString(payload, "remote_path"),
		)

	case "download":
		return s.PullArtifactToWorkspace(
			ctx,
			parseString(payload, "endpoint"),
			parseString(payload, "remote_path"),
			parseString(payload, "workspace"),
			parseString(payload, "connection_id"),
			parseString(payload, "session_id"),
			parseString(payload, "output_dir"),
		)

	case "mount_drive":
		return s.MountDriveOnRuntime(
			ctx,
			parseString(payload, "endpoint"),
			parseString(payload, "drive_cache_dir"),
			parseString(payload, "job_id"),
		)

	case "confirm_drive_auth":
		ep := parseString(payload, "endpoint")
		return map[string]any{"ok": s.ConfirmDriveAuth(ep), "endpoint": ep}, nil

	case "preauth_drive":
		req := PreauthDriveRequest{
			DriveCacheDir: parseString(payload, "drive_cache_dir"),
			Endpoint:      parseString(payload, "endpoint"),
			ForceNewCPU:   parseBool(payload["force_new_cpu"], false),
		}
		st, err := s.StartDrivePreauth(ctx, req)
		if err != nil {
			return nil, err
		}
		waitSec := parseInt(payload["wait_sec"], 15)
		if waitSec > 30 {
			waitSec = 30
		}
		if waitSec > 0 && st != nil {
			ready := s.WaitDrivePreauthReady(ctx, st.ID, time.Duration(waitSec)*time.Second)
			return ready, nil
		}
		return st, nil

	case "handoff":
		return s.HandoffRuntime(ctx, parseString(payload, "endpoint"), HandoffRuntimeRequest{
			TargetBotID:  parseString(payload, "target_bot_id"),
			AgentID:      parseString(payload, "agent_id"),
			SessionID:    parseString(payload, "session_id"),
			SessionKey:   parseString(payload, "session_key"),
			Title:        parseString(payload, "title"),
			Prompt:       parseString(payload, "prompt"),
			OutputDir:    parseString(payload, "output_dir"),
			Workspace:    parseString(payload, "workspace"),
			ConnectionID: parseString(payload, "connection_id"),
			ResetKernel:  parseOptionalBool(payload["reset_kernel"]),
			KeepGPUAlive: parseOptionalBool(payload["keep_gpu_alive"]),
		})

	case "relay_protect":
		ep := parseString(payload, "endpoint")
		if ep == "" {
			rt, err := s.resolveRuntimeWithProxy(ctx, "")
			if err != nil {
				return nil, err
			}
			ep = rt.Endpoint
		}
		protected := parseBool(payload["protected"], true)
		return s.SetRuntimeRelayProtected(ep, protected)

	case "stop":
		endpoint := parseString(payload, "endpoint")
		return s.StopRuntimeFromAgent(
			ctx,
			endpoint,
			parseBool(payload["all"], false),
			parseBool(payload["force"], false),
		)

	default:
		return nil, fmt.Errorf("%w: unknown colab-compute capability %q", ErrNotFound, capID)
	}
}

// CollectSignals reports failed or circuit-broken Colab jobs to Astrorder's diagnostic feed.
func (s *Service) CollectSignals(_ context.Context, kind string, q pluginhost.SignalQuery) ([]pluginhost.SignalItem, error) {
	if kind != "" && kind != SignalKindComputeAlerts {
		return nil, nil
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 5
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]pluginhost.SignalItem, 0, limit)
	for i := len(s.jobOrder) - 1; i >= 0 && len(out) < limit; i-- {
		j := s.jobs[s.jobOrder[i]]
		if j == nil || (j.State != JobStateFailed && j.State != JobStateCircuitBroken) {
			continue
		}
		if q.Workspace != "" && j.Workspace != "" && j.Workspace != q.Workspace {
			continue
		}
		out = append(out, pluginhost.SignalItem{
			SourcePlugin: PluginID,
			Kind:         SignalKindComputeAlerts,
			Title:        fmt.Sprintf("Colab 任务异常：%s (%s)", j.Title, j.State),
			Detail:       j.LastError,
			Severity:     "warning",
			Timestamp:    j.UpdatedAt,
			Meta: map[string]any{
				"job_id":         j.ID,
				"error_category": string(j.ErrorCategory),
			},
		})
	}
	return out, nil
}

func decodeJSONBody(r *http.Request, dst any) error {
	if r == nil || r.Body == nil {
		return fmt.Errorf("%w: empty request body", ErrInvalid)
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, maxJSONBodySize))
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("%w: invalid JSON payload", ErrInvalid)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"error": message})
}

func writeServiceError(w http.ResponseWriter, err error) {
	if err == nil {
		return
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		status := apiErr.StatusCode
		if status < 400 || status > 599 {
			status = http.StatusBadGateway
		}
		writeJSON(w, status, map[string]any{
			"error":    apiErr.Message,
			"category": string(apiErr.Category),
		})
		return
	}
	switch {
	case errors.Is(err, ErrInvalid):
		writeJSONError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, ErrUnauthorized):
		writeJSONError(w, http.StatusUnauthorized, err.Error())
	case errors.Is(err, ErrNotFound):
		writeJSONError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrDisabled):
		writeJSONError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, ErrConflict):
		writeJSONError(w, http.StatusConflict, err.Error())
	default:
		writeJSONError(w, http.StatusBadGateway, err.Error())
	}
}

func parseString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key].(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(v)
}

func parseBool(raw any, fallback bool) bool {
	if b := parseOptionalBool(raw); b != nil {
		return *b
	}
	return fallback
}

func parseOptionalBool(raw any) *bool {
	switch v := raw.(type) {
	case bool:
		return &v
	case string:
		lower := strings.ToLower(strings.TrimSpace(v))
		if lower == "true" || lower == "1" || lower == "yes" {
			t := true
			return &t
		}
		if lower == "false" || lower == "0" || lower == "no" {
			f := false
			return &f
		}
	}
	return nil
}

func parseInt(raw any, fallback int) int {
	if v := parseOptionalInt(raw); v != nil {
		return *v
	}
	return fallback
}

func parseOptionalInt(raw any) *int {
	switch v := raw.(type) {
	case int:
		return &v
	case int64:
		n := int(v)
		return &n
	case float64:
		n := int(v)
		return &n
	case json.Number:
		if n, err := v.Int64(); err == nil {
			i := int(n)
			return &i
		}
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return &n
		}
	}
	return nil
}

func parseStringSlice(raw any) []string {
	switch v := raw.(type) {
	case []string:
		return cleanStringList(v)
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	case string:
		parts := strings.Split(v, ",")
		return cleanStringList(parts)
	default:
		return nil
	}
}
