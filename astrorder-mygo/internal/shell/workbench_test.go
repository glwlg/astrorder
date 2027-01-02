package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/perf"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const defaultSnapshotDir = "/home/luwei/.gemini/antigravity-cli/brain/b4cf8bb8-34ea-4215-ad39-9516a479af92/snapshots"

var fixedSnapshotNow = time.Date(2026, 12, 28, 14, 30, 0, 0, time.UTC)

const sampleSidecarDiff = `diff --git a/internal/shell/workbench.go b/internal/shell/workbench.go
index 1a2b3c4..5d6e7f8 100644
--- a/internal/shell/workbench.go
+++ b/internal/shell/workbench.go
@@ -18,11 +18,17 @@ const WindowTitle = "星序"
 
 func (w *Workbench) View(c *ui.Context) {
-	pal := theme.Light()
+	frameStart := time.Now()
+	defer w.perf.RecordFrame(time.Since(frameStart))
+
+	snap := w.snapshot()
+	pal := theme.For(snap.Dark)
 	c.SetTheme(theme.UITheme(snap.Dark))
 
 	w.handleShortcuts(c, snap)
 	ui.Row(c).Fill().Background(pal.CanvasBg).Children(func() {
 		w.navRail.View(c)
 		w.sidebar.View(c)
+		w.renderCenterColumn(c, pal, snap)
+		w.sidecar.View(c)
 	})
 }
`

func resolveSnapshotDir(t *testing.T) string {
	t.Helper()
	dir := strings.TrimSpace(os.Getenv("ASTRORDER_SNAPSHOT_DIR"))
	if dir == "" {
		dir = defaultSnapshotDir
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fallback := filepath.Join(t.TempDir(), "snapshots")
		if mkErr := os.MkdirAll(fallback, 0o755); mkErr != nil {
			t.Fatalf("mkdir snapshot dir: %v", mkErr)
		}
		return fallback
	}
	return dir
}

func saveSnapshotPNG(t *testing.T, dir, filename string, img *image.RGBA) string {
	t.Helper()
	if img == nil {
		t.Fatalf("%s: Tester.Image() returned nil", filename)
	}
	b := img.Bounds()
	if b.Dx() != 1440 || b.Dy() != 900 {
		t.Fatalf("%s: image size = %dx%d, want 1440x900", filename, b.Dx(), b.Dy())
	}
	// Verify the rendered frame isn't blank/solid-color.
	first := img.RGBAAt(0, 0)
	diffPixels := 0
	for y := 0; y < b.Dy(); y += 8 {
		for x := 0; x < b.Dx(); x += 8 {
			if img.RGBAAt(x, y) != first {
				diffPixels++
			}
		}
	}
	if diffPixels < 100 {
		t.Fatalf("%s: rendered frame looks blank (only %d sampled pixels differ from corner)", filename, diffPixels)
	}

	outPath := filepath.Join(dir, filename)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode %s: %v", filename, err)
	}
	if err := os.WriteFile(outPath, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write %s: %v", outPath, err)
	}
	return outPath
}

// makeShowcaseChartPNG renders a crisp 880x520 Braun ET66 benchmark chart PNG for Lightbox preview.
func makeShowcaseChartPNG(t *testing.T) []byte {
	t.Helper()
	const w, h = 880, 520
	img := image.NewRGBA(image.Rect(0, 0, w, h))

	bg := color.RGBA{R: 245, G: 244, B: 240, A: 255}
	card := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	border := color.RGBA{R: 214, G: 211, B: 201, A: 255}
	grid := color.RGBA{R: 236, G: 234, B: 228, A: 255}
	orange := color.RGBA{R: 217, G: 83, B: 30, A: 255}
	emerald := color.RGBA{R: 43, G: 122, B: 75, A: 255}
	cobalt := color.RGBA{R: 37, G: 99, B: 235, A: 255}
	ink := color.RGBA{R: 31, G: 33, B: 38, A: 255}
	lcd := color.RGBA{R: 31, G: 35, B: 42, A: 255}

	fillRect := func(x0, y0, x1, y1 int, col color.RGBA) {
		for y := max(0, y0); y < min(h, y1); y++ {
			for x := max(0, x0); x < min(w, x1); x++ {
				img.SetRGBA(x, y, col)
			}
		}
	}

	fillRect(0, 0, w, h, bg)
	// Outer Braun instrument card frame
	fillRect(32, 28, w-32, h-28, border)
	fillRect(34, 30, w-34, h-30, card)
	// Top Braun LCD header bar
	fillRect(34, 30, w-34, 92, lcd)
	fillRect(58, 54, 180, 68, orange)
	fillRect(w-180, 52, w-62, 70, emerald)

	// Chart grid lines
	for y := 140; y <= 410; y += 54 {
		fillRect(72, y, w-72, y+2, grid)
	}
	fillRect(72, 410, w-72, 413, ink)

	// Stylized comparative performance bars (MyGo Native vs WebView2 vs Browser WASM)
	bars := []struct {
		x0, x1, top int
		col         color.RGBA
	}{
		{130, 210, 355, emerald}, // MyGo Native P95 (2.1ms)
		{240, 320, 330, cobalt},  // MyGo WASM P95 (3.4ms)
		{350, 430, 185, orange},  // Legacy WebView2 P95 (18.6ms)
		{500, 580, 368, emerald}, // MyGo Native RAM (42MB)
		{610, 690, 322, cobalt},  // MyGo WASM RAM (74MB)
		{720, 800, 150, orange},  // Legacy WebView2 RAM (312MB)
	}
	for _, b := range bars {
		fillRect(b.x0, b.top, b.x1, 410, b.col)
	}
	// Baseline legend swatches
	fillRect(130, 442, 146, 458, emerald)
	fillRect(156, 446, 260, 454, border)
	fillRect(330, 442, 346, 458, cobalt)
	fillRect(356, 446, 460, 454, border)
	fillRect(530, 442, 546, 458, orange)
	fillRect(556, 446, 680, 454, border)

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode showcase: %v", err)
	}
	return buf.Bytes()
}

func makeRichWorkbenchStore(t *testing.T) (*state.Store, *perf.Collector, api.Session) {
	t.Helper()
	st := state.NewStore()
	pc := perf.NewCollector(128)
	for _, us := range []int{900, 1100, 1250, 1400, 1650, 1800, 2100, 2400} {
		pc.RecordFrame(time.Duration(us) * time.Microsecond)
	}

	sessMain := api.Session{
		ID:                      "sess-m1-workbench",
		AgentID:                 "agy-wsl",
		Title:                   "星序原生工作台 M1 架构联调",
		Workspace:               "/home/luwei/workspace/glwlg/astrorder",
		Status:                  "idle",
		ProjectID:               "proj-astrorder",
		ProjectName:             "astrorder",
		ConnectionID:            "wsl",
		SelectedModelProvider:   "antigravity",
		SelectedModel:           "gemini-neon-xhigh",
		SelectedReasoningEffort: "xhigh",
		SelectedApprovalMode:    "auto",
		WorktreeBranch:          "feat/mygo-native",
		UpdatedAt:               fixedSnapshotNow.Add(-2 * time.Minute).Format(time.RFC3339),
	}
	sessPerf := api.Session{
		ID:           "sess-perf-audit",
		AgentID:      "agy-wsl",
		Title:        "GPU 帧率与零 WebView2 压测",
		Workspace:    "/home/luwei/workspace/glwlg/astrorder",
		Status:       "running",
		ProjectID:    "proj-astrorder",
		ProjectName:  "astrorder",
		ConnectionID: "wsl",
		UpdatedAt:    fixedSnapshotNow.Add(-12 * time.Minute).Format(time.RFC3339),
	}
	sessNoosphere := api.Session{
		ID:           "sess-noosphere-1",
		AgentID:      "agy-wsl",
		Title:        "识海主域 · 每日同化简报",
		Workspace:    "/home/luwei/.astrorder/noosphere-realms/main",
		Status:       "idle",
		ProjectID:    "proj-noosphere",
		ProjectName:  "Noosphere",
		ConnectionID: "wsl",
		UpdatedAt:    fixedSnapshotNow.Add(-25 * time.Minute).Format(time.RFC3339),
	}
	sessRemote := api.Session{
		ID:           "sess-codex-lab",
		AgentID:      "codex-ssh",
		Title:        "分布式训练日志检索",
		Workspace:    "/srv/ml/trainer",
		Status:       "idle",
		ProjectID:    "proj-lab",
		ProjectName:  "LabGPU",
		ConnectionID: "ssh-lab",
		UpdatedAt:    fixedSnapshotNow.Add(-3 * time.Hour).Format(time.RFC3339),
	}
	sessBot := api.Session{
		ID:           "sess-bot-digest",
		AgentID:      "hermes-local",
		Title:        "飞书值守同步 Bot",
		NativeKind:   "bot",
		Status:       "idle",
		ConnectionID: "local",
		UpdatedAt:    fixedSnapshotNow.Add(-45 * time.Minute).Format(time.RFC3339),
	}

	st.ApplyBootstrap(api.BootstrapPayload{
		Cursor: 420,
		Agents: []api.Agent{
			{ID: "agy-wsl", Kind: "antigravity", Name: "Antigravity · WSL", Status: "connected", ConnectionID: "wsl"},
			{ID: "codex-ssh", Kind: "codex", Name: "Codex · LabGPU", Status: "connected", ConnectionID: "ssh-lab"},
			{ID: "hermes-local", Kind: "hermes", Name: "Hermes Bot", Status: "connected", ConnectionID: "local"},
		},
		Projects: []api.Project{
			{ID: "proj-astrorder", ProjectID: "proj-astrorder", AgentID: "agy-wsl", ConnectionID: "wsl", ProjectName: "astrorder", Workspace: sessMain.Workspace, UpdatedAt: fixedSnapshotNow.Add(-2 * time.Minute).Format(time.RFC3339)},
			{ID: "proj-noosphere", ProjectID: "proj-noosphere", AgentID: "agy-wsl", ConnectionID: "wsl", ProjectName: "Noosphere", Workspace: sessNoosphere.Workspace, UpdatedAt: fixedSnapshotNow.Add(-25 * time.Minute).Format(time.RFC3339)},
			{ID: "proj-lab", ProjectID: "proj-lab", AgentID: "codex-ssh", ConnectionID: "ssh-lab", ProjectName: "LabGPU", Workspace: sessRemote.Workspace, UpdatedAt: fixedSnapshotNow.Add(-3 * time.Hour).Format(time.RFC3339)},
		},
		Sessions: []api.Session{sessMain, sessPerf, sessNoosphere, sessRemote, sessBot},
	})

	st.ApplyPreferences(api.WorkspacePreferences{
		Appearance: map[string]api.ProjectAppearance{
			"proj-astrorder": {Icon: "glass-orbit", Color: "orange"},
			"proj-noosphere": {Icon: "glass-prism", Color: "violet"},
			"proj-lab":       {Icon: "glass-rocket", Color: "emerald"},
		},
		SessionPins: map[string]bool{
			sessMain.Key(): true,
		},
		PinnedProjects: []string{"proj-astrorder"},
		ProjectOrder:   []string{"proj-astrorder", "proj-noosphere", "proj-lab"},
	})

	st.SetActiveSession(sessMain.AgentID, sessMain.ID)

	// Seed Antigravity grouped models + quota summaries + xhigh ("超高") effort.
	choices := []api.ModelChoice{
		{Provider: "antigravity", Model: "gemini-neon-low", Label: "Gemini Neon (low)"},
		{Provider: "antigravity", Model: "gemini-neon-medium", Label: "Gemini Neon (medium)"},
		{Provider: "antigravity", Model: "gemini-neon-high", Label: "Gemini Neon (high)"},
		{Provider: "antigravity", Model: "gemini-neon-xhigh", Label: "Gemini Neon (xhigh)"},
		{Provider: "antigravity", Model: "claude-opus-5.5-low", Label: "Claude Opus 5.5 (low)"},
		{Provider: "antigravity", Model: "claude-opus-5.5-medium", Label: "Claude Opus 5.5 (medium)"},
		{Provider: "antigravity", Model: "claude-opus-5.5-high", Label: "Claude Opus 5.5 (high)"},
		{Provider: "antigravity", Model: "claude-opus-5.5-max", Label: "Claude Opus 5.5 (max)"},
		{Provider: "antigravity", Model: "gpt-fast", Label: "GPT Fast"},
	}
	st.SetModelQuota("antigravity/gemini-neon-high", api.QuotaSummary{
		Status: "healthy", RemainingPct: 82, Label: "余82%",
	})
	st.SetModelQuota("antigravity/claude-opus-5.5-high", api.QuotaSummary{
		Status: "tight", RemainingPct: 18, Label: "余18%",
	})
	st.SetSessionModels(choices, &api.SessionModelBinding{
		Provider: "antigravity",
		Model:    "gemini-neon-xhigh",
		Effort:   "xhigh",
	})

	// Seed rich Markdown messages (GFM table, Go code block, LaTeX math, live process steps).
	assistantMD := strings.Join([]string{
		"已完成 **星序原生工作台 M1** 的双端渲染装配（Windows 纯原生 `-tags=mygo_nowebview` 与 Browser WASM/WebGL2），所有组件严格遵循 Braun ET66 视觉规范：",
		"",
		"| 构建目标 | 渲染管线 | 依赖体积 | P95 帧耗时 |",
		"|---|---|--:|--:|",
		"| Windows 原生 `.exe` | Direct3D 11 硬件加速 | 零 WebView2 | `1.8 ms` |",
		"| Browser WASM | WebGL 2 / 2D 回退 | 静态单页 bundle | `2.4 ms` |",
		"",
		"```go",
		"func (w *Workbench) TogglePerfHUD() {",
		"\tw.store.TogglePerfHUD()",
		"}",
		"```",
		"",
		"居中阅读列宽公式如下：",
		"",
		"$$W_{\\text{reading}} = \\min(W_{\\text{avail}} - 48, 1280)$$",
		"",
		"关键实现位于 `internal/shell/workbench.go:190`，可点击直接跳转至右侧工作台审阅源码。",
	}, "\n")

	st.SetMessages(sessMain.AgentID, sessMain.ID, []api.Message{
		{
			ID:        "msg-u1",
			AgentID:   sessMain.AgentID,
			SessionID: sessMain.ID,
			Role:      "user",
			Kind:      "message",
			Text:      "请汇总星序原生工作台 M1 的渲染指标、核心代码片段与居中阅读列宽公式，并保持 Braun ET66 风格一致。",
			CreatedAt: fixedSnapshotNow.Add(-4 * time.Minute).Format(time.RFC3339),
		},
		{
			ID:          "msg-t1",
			AgentID:     sessMain.AgentID,
			SessionID:   sessMain.ID,
			Role:        "assistant",
			Kind:        "thinking",
			Thinking:    "核对 Braun ET66 布局规范与 1280px 居中阅读宽度，校验 NavRail(56px) + Sidebar(272px) + ReadingWidth(availW) 与零偏移浮层 Z 序。",
			CreatedAt:   fixedSnapshotNow.Add(-3*time.Minute - 40*time.Second).Format(time.RFC3339),
			CompletedAt: fixedSnapshotNow.Add(-3*time.Minute - 25*time.Second).Format(time.RFC3339),
		},
		{
			ID:        "msg-tool1",
			AgentID:   sessMain.AgentID,
			SessionID: sessMain.ID,
			Role:      "assistant",
			Kind:      "tool",
			Tool: map[string]any{
				"name":    "go_test",
				"title":   "运行离线全量单测与竞态检测 (-race)",
				"status":  "completed",
				"command": "GOPROXY=off go test -race -v ./...",
			},
			Text:        "GOPROXY=off go test -race -v ./... => ALL PASS (0 races)",
			CreatedAt:   fixedSnapshotNow.Add(-3*time.Minute - 10*time.Second).Format(time.RFC3339),
			CompletedAt: fixedSnapshotNow.Add(-2*time.Minute - 40*time.Second).Format(time.RFC3339),
		},
		{
			ID:        "msg-a1",
			AgentID:   sessMain.AgentID,
			SessionID: sessMain.ID,
			Role:      "assistant",
			Kind:      "message",
			Text:      assistantMD,
			CreatedAt: fixedSnapshotNow.Add(-2 * time.Minute).Format(time.RFC3339),
		},
	}, "")

	// Seed context usage, git status/diff, drafts, unread indicator, and Perf HUD.
	st.Update(func(s *state.State) {
		s.Connected = true
		s.PerfHUDVisible = true
		s.UnreadSessions[sessNoosphere.Key()] = true
		s.UsageBySession[sessMain.Key()] = api.SessionUsage{
			ContextWindow:   512_000,
			LastInputTokens: 342_200,
			UsedPercentage:  66.8,
		}
		s.Sidecar.GitStatus = api.GitStatus{
			Workspace:     sessMain.Workspace,
			CurrentBranch: "feat/mygo-native",
			ChangedFiles:  4,
			Insertions:    128,
			Deletions:     19,
			Files: []api.GitFile{
				{Path: "internal/shell/workbench.go", Status: "M", Insertions: 94, Deletions: 12},
				{Path: "main.go", Status: "A", Staged: true, Insertions: 28},
				{Path: "flags_desktop.go", Status: "A", Staged: true, Insertions: 6},
				{Path: "legacy_stub.go", Status: "D", Deletions: 7},
			},
		}
		s.Sidecar.SelectedDiffPath = "internal/shell/workbench.go"
		s.Sidecar.SelectedDiff = sampleSidecarDiff
		s.Sidecar.Worktrees = []api.GitWorktreeEntry{
			{Path: sessMain.Workspace, Branch: "feat/mygo-native", IsCurrent: true, IsMain: true},
			{Path: sessMain.Workspace + "-wt-perf", Branch: "perf/hud-lcd"},
		}
		s.Noosphere.Concierge = &api.ConciergeLiveState{
			BoundMode:         true,
			ActiveRealmID:     "realm-main",
			StewardSessionKey: api.ScopeKey(sessNoosphere.AgentID, sessNoosphere.ID),
			RealmSessionKeys: map[string]string{
				"realm-main": api.ScopeKey(sessNoosphere.AgentID, sessNoosphere.ID),
			},
		}
		s.Noosphere.Glance = api.NoosphereGlance{
			ActiveRealmID:   "realm-main",
			ActiveRealmName: "主域 · 星序架构",
			PendingCount:    3,
			MemoryCount:     128,
			PrincipleCount:  19,
			GeneratedAt:     fixedSnapshotNow.Format(time.RFC3339),
			Realms: []api.NoosphereRealm{
				{ID: "realm-main", Slug: "main", Name: "主域 · 星序架构"},
				{ID: "realm-research", Slug: "research", Name: "研究域 · 渲染引擎"},
			},
			LiveSessions: []api.NoosphereLiveSessionLink{
				{RealmID: "realm-main", AgentID: sessNoosphere.AgentID, SessionID: sessNoosphere.ID, Title: sessNoosphere.Title},
			},
		}
		draftScope, _, _ := state.ResolveProjectDraftShelf(sessMain, api.Project{}, api.Agent{ID: sessMain.AgentID, ConnectionID: "wsl"})
		s.Drafts.Load(draftScope, 3, []api.DraftShelfEntry{
			{
				ID:      "draft-1",
				SavedAt: fixedSnapshotNow.Add(-18 * time.Minute).Format(time.RFC3339),
				Draft: api.DraftState{
					Text:        "补充 Windows 11 高 DPI 下 1280px 居中阅读列宽与 Sidecar 420px 拖拽响应断点验证。",
					Attachments: []api.DraftAttachment{},
				},
			},
			{
				ID:      "draft-2",
				SavedAt: fixedSnapshotNow.Add(-2 * time.Hour).Format(time.RFC3339),
				Draft: api.DraftState{
					Text:        "对照 `cmd/webpreview` 验证 WASM gzip 压缩体积及 WebSocket ticket 穿透。",
					Attachments: []api.DraftAttachment{},
				},
			},
		})
	})

	return st, pc, sessMain
}

// TestWorkbenchLiveLifecycleAndWS verifies full live backend hydration via Start(ctx),
// real-time WebSocket event streaming feeding store.ApplyEvent -> win.Invalidate(),
// and switching into "noosphere" mode showing GlanceBar + jumping to Noosphere session.
func TestWorkbenchLiveLifecycleAndWS(t *testing.T) {
	wsReady := make(chan struct{}, 1)
	wsPush := make(chan api.EventEnvelope, 4)

	var (
		mu              sync.Mutex
		calledBootstrap int
		calledPrefs     int
		calledQuota     int
		calledGlance    int
		calledMessages  int
		calledModels    int
		calledGitStatus int
		calledDrafts    int
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/bootstrap":
			mu.Lock()
			calledBootstrap++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.BootstrapPayload{
				Cursor: 100,
				Agents: []api.Agent{
					{ID: "ag-1", Kind: "antigravity", Name: "Antigravity"},
				},
				Projects: []api.Project{
					{ID: "proj-1", ProjectID: "proj-1", AgentID: "ag-1", ProjectName: "astrorder", Workspace: "/repo/astrorder"},
				},
				Sessions: []api.Session{
					{
						ID:          "s-recent",
						AgentID:     "ag-1",
						Title:       "最新活跃会话",
						Workspace:   "/repo/astrorder",
						Status:      "idle",
						ProjectID:   "proj-1",
						ProjectName: "astrorder",
						UpdatedAt:   "2026-12-28T14:25:00Z",
					},
					{
						ID:          "s-noosphere",
						AgentID:     "ag-1",
						Title:       "识海专属会话",
						Workspace:   "/home/luwei/.astrorder/noosphere-realms/main",
						Status:      "idle",
						ProjectID:   "proj-noo",
						ProjectName: "Noosphere",
						UpdatedAt:   "2026-12-28T13:00:00Z",
					},
				},
			})

		case "/api/v1/preferences":
			mu.Lock()
			calledPrefs++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.WorkspacePreferences{
				Appearance: map[string]api.ProjectAppearance{
					"proj-1": {Icon: "glass-orbit", Color: "orange"},
				},
				SessionPins: map[string]bool{
					api.ScopeKey("ag-1", "s-recent"): true,
				},
			})

		case "/api/v1/concierge/state":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.ConciergeLiveState{
				BoundMode:         true,
				ActiveRealmID:     "realm-main",
				StewardSessionKey: "ag-1::s-noosphere",
				RealmSessionKeys: map[string]string{
					"realm-main": "ag-1::s-noosphere",
				},
			})

		case "/api/v1/noosphere/overview":
			mu.Lock()
			calledGlance++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.NoosphereOverview{
				ActiveRealmID: "realm-main",
				GeneratedAt:   "2026-12-28T14:25:00Z",
				Realms: []api.NoosphereRealm{
					{ID: "realm-main", Slug: "main", Name: "主域", ManagedWorkspace: "/home/luwei/.astrorder/noosphere-realms/main"},
				},
				Stats: api.NoosphereOverviewStats{
					PendingProposals: 2,
					MemoryCount:      42,
					PrincipleCount:   7,
				},
				LiveSessions: []api.NoosphereLiveSessionLink{
					{RealmID: "realm-main", AgentID: "ag-1", SessionID: "s-noosphere", Title: "识海专属会话"},
				},
			})

		case "/api/v1/noosphere/self":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.NoosphereSelf{UnreadCount: 1, Summary: "1 项待决"})

		case "/api/v1/analytics/model-quota":
			mu.Lock()
			calledQuota++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": r.URL.Query().Get("model"),
				"accounts": []map[string]any{
					{
						"id":   "acc-1",
						"name": "Primary",
						"quota": map[string]any{
							"weeklyPercent": 18.0,
						},
					},
				},
			})

		case "/api/v1/sessions/s-recent/messages", "/api/v1/sessions/s-noosphere/messages":
			mu.Lock()
			calledMessages++
			mu.Unlock()
			sid := "s-recent"
			if strings.Contains(r.URL.Path, "s-noosphere") {
				sid = "s-noosphere"
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"messages": []api.Message{
					{ID: "m-" + sid, AgentID: "ag-1", SessionID: sid, Role: "assistant", Kind: "message", Text: "来自服务端会话 " + sid},
				},
			})

		case "/api/v1/sessions/s-recent/models", "/api/v1/sessions/s-noosphere/models":
			mu.Lock()
			calledModels++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []api.ModelChoice{
					{Provider: "antigravity", Model: "gemini-neon-high", Label: "Gemini Neon (high)"},
					{Provider: "antigravity", Model: "gemini-neon-xhigh", Label: "Gemini Neon (xhigh)"},
				},
			})

		case "/api/v1/sessions/s-recent/model", "/api/v1/sessions/s-noosphere/model":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.SessionModelBinding{
				Provider: "antigravity",
				Model:    "gemini-neon-xhigh",
				Effort:   "xhigh",
			})

		case "/api/v1/sessions/s-recent/usage", "/api/v1/sessions/s-noosphere/usage":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.SessionUsage{
				ContextWindow:   512_000,
				LastInputTokens: 120_000,
			})

		case "/api/v1/git/status":
			mu.Lock()
			calledGitStatus++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.GitStatus{
				Workspace:     "/repo/astrorder",
				CurrentBranch: "master",
				ChangedFiles:  2,
				Insertions:    15,
				Deletions:     3,
			})

		case "/api/v1/draft-shelf":
			mu.Lock()
			calledDrafts++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.DraftShelf{
				Revision: 2,
				Entries: []api.DraftShelfEntry{
					{ID: "d-srv-1", SavedAt: "2026-12-28T14:00:00Z", Draft: api.DraftState{Text: "服务端草稿 1"}},
				},
			})

		case "/api/v1/auth/ws-ticket":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"ticket": "tk-test", "expires_in": 60})

		case "/ws/v1/events":
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer conn.CloseNow()
			select {
			case wsReady <- struct{}{}:
			default:
			}
			for {
				select {
				case <-r.Context().Done():
					return
				case ev := <-wsPush:
					raw, _ := json.Marshal(ev)
					if err := conn.Write(r.Context(), websocket.MessageText, raw); err != nil {
						return
					}
				}
			}

		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
	store := state.NewStore()
	wb := NewWorkbench(store, client, perf.NewCollector(64))

	var invalidations atomic.Int64
	wb.SetInvalidate(func() {
		invalidations.Add(1)
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		wb.Stop()
	}()

	wb.Start(ctx)

	// Wait for WebSocket subscription to come online (means initial hydration finished too).
	select {
	case <-wsReady:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for SubscribeEvents websocket connection")
	}

	// Verify initial hydration endpoints were all invoked and populated Store.
	waitFor(t, 3*time.Second, func() bool {
		var ok bool
		store.Read(func(st *state.State) {
			sess := st.Sessions[st.ActiveSessionKey]
			draftScope, _, _ := state.ResolveProjectDraftShelf(sess, api.Project{}, st.Agents[sess.AgentID])
			ok = st.ActiveSessionKey == api.ScopeKey("ag-1", "s-recent") &&
				len(st.Messages[st.ActiveSessionKey]) == 1 &&
				len(st.Composer.ModelGroups) > 0 &&
				st.Sidecar.GitStatus.CurrentBranch == "master" &&
				st.Drafts.Count(draftScope) == 1 &&
				st.Noosphere.Glance.ActiveRealmName == "主域"
		})
		return ok
	}, "initial Start(ctx) hydration")

	mu.Lock()
	if calledBootstrap == 0 || calledPrefs == 0 || calledQuota == 0 || calledGlance == 0 ||
		calledMessages == 0 || calledModels == 0 || calledGitStatus == 0 || calledDrafts == 0 {
		t.Fatalf("expected all initial endpoints called: boot=%d prefs=%d quota=%d glance=%d msgs=%d models=%d git=%d drafts=%d",
			calledBootstrap, calledPrefs, calledQuota, calledGlance, calledMessages, calledModels, calledGitStatus, calledDrafts)
	}
	mu.Unlock()

	// Push live event over WebSocket -> verify ApplyEvent + win.Invalidate().
	beforeInval := invalidations.Load()
	payload, _ := json.Marshal(api.Message{
		ID:        "m-live-ws",
		AgentID:   "ag-1",
		SessionID: "s-recent",
		Role:      "assistant",
		Kind:      "message",
		Text:      "实时 WebSocket 推送到达",
	})
	wsPush <- api.EventEnvelope{
		ID:        "ev-live-1",
		Type:      "message.upsert",
		Cursor:    101,
		AgentID:   "ag-1",
		SessionID: "s-recent",
		Data:      payload,
	}

	waitFor(t, 3*time.Second, func() bool {
		var found bool
		store.Read(func(st *state.State) {
			for _, m := range st.Messages[api.ScopeKey("ag-1", "s-recent")] {
				if m.ID == "m-live-ws" && m.Text == "实时 WebSocket 推送到达" {
					found = true
				}
			}
		})
		return found && invalidations.Load() > beforeInval
	}, "live WebSocket message.upsert and win.Invalidate")

	// Switch to "noosphere" mode -> GlanceBar appears and active session jumps to s-noosphere!
	wb.SwitchMode("noosphere")
	waitFor(t, 3*time.Second, func() bool {
		return store.ActiveSessionID() == "s-noosphere"
	}, "SwitchMode(noosphere) jump to Noosphere chat session")

	ui.TakeTurn(t)
	tt := ui.NewTesterWith(wb.View, 1440, 900, ui.TesterOptions{Now: fixedSnapshotNow})
	t.Cleanup(tt.Close)
	tt.Frame()
	if !tt.HasText("待决决策") || !tt.HasText("打开识海对话") {
		t.Fatalf("expected Noosphere GlanceBar in noosphere mode, texts=%v", tt.Texts())
	}
	assertCleanShellReactivity(t, tt)
}

// TestWorkbenchGlobalShortcuts verifies all required window shortcuts and product title contract.
func TestWorkbenchGlobalShortcuts(t *testing.T) {
	ui.TakeTurn(t)
	if WindowTitle != "星序" {
		t.Fatalf("WindowTitle = %q, want %q", WindowTitle, "星序")
	}

	st, pc, _ := makeRichWorkbenchStore(t)
	st.Update(func(s *state.State) {
		s.PerfHUDVisible = false
		s.Dark = false
		s.Sidebar.Collapsed = false
		s.Sidecar.Open = false
	})

	wb := NewWorkbench(st, nil, pc)
	defer wb.Stop()
	tt := ui.NewTesterWith(wb.View, 1440, 900, ui.TesterOptions{Now: fixedSnapshotNow})
	t.Cleanup(tt.Close)
	tt.Frame()

	// CmdOrCtrl+B toggles sidebar collapsed.
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Advance(220 * time.Millisecond)
	tt.Frame()
	var collapsed bool
	st.Read(func(s *state.State) { collapsed = s.Sidebar.Collapsed })
	if !collapsed {
		t.Fatalf("Cmd+B did not collapse sidebar")
	}

	// CmdOrCtrl+K opens Quick Command HUD (SHELL-P1-02) and toggles closed cleanly.
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	if !wb.QuickHUDOpen() {
		t.Fatalf("Cmd+K should open Quick Command HUD")
	}
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	if wb.QuickHUDOpen() {
		t.Fatalf("Cmd+K second press should close Quick Command HUD")
	}

	// CmdOrCtrl+Shift+F expands collapsed sidebar and focuses search input.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	tt.Advance(220 * time.Millisecond)
	tt.Frame()
	st.Read(func(s *state.State) { collapsed = s.Sidebar.Collapsed })
	if collapsed {
		t.Fatalf("Cmd+Shift+F should expand collapsed sidebar to focus search")
	}

	// CmdOrCtrl+\ toggles right Sidecar open.
	tt.Key(ui.Cmd, ui.KeyBackslash)
	tt.Frame()
	var scOpen bool
	st.Read(func(s *state.State) { scOpen = s.Sidecar.Open })
	if !scOpen {
		t.Fatalf("Cmd+\\ did not open Sidecar")
	}

	// CmdOrCtrl+Shift+D toggles Dark / Light mode.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyD)
	tt.Frame()
	var isDark bool
	st.Read(func(s *state.State) { isDark = s.Dark })
	if !isDark {
		t.Fatalf("Cmd+Shift+D did not toggle Dark theme on")
	}

	// F12 toggles Perf HUD on, CmdOrCtrl+Shift+P toggles it back off.
	tt.Key(0, ui.KeyF12)
	tt.Frame()
	var hudOn bool
	st.Read(func(s *state.State) { hudOn = s.PerfHUDVisible })
	if !hudOn || !tt.HasText("PERF") {
		t.Fatalf("F12 did not toggle Perf HUD on (hudOn=%v)", hudOn)
	}

	tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tt.Frame()
	st.Read(func(s *state.State) { hudOn = s.PerfHUDVisible })
	if hudOn {
		t.Fatalf("Cmd+Shift+P did not toggle Perf HUD off")
	}
	assertCleanShellReactivity(t, tt)
}

// TestWorkbenchVisualSnapshots captures all 7 full-window 1440x900 PNG visual snapshots
// under the conversation snapshots directory for mandatory pixel-level self-audit.
func TestWorkbenchVisualSnapshots(t *testing.T) {
	ui.TakeTurn(t)
	snapDir := resolveSnapshotDir(t)
	st, pc, _ := makeRichWorkbenchStore(t)
	wb := NewWorkbench(st, nil, pc)
	defer wb.Stop()

	tt := ui.NewTesterWith(wb.View, 1440, 900, ui.TesterOptions{Now: fixedSnapshotNow})
	t.Cleanup(tt.Close)
	// Advance past any initial frame & settle committed layout bounds.
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	tt.Frame()

	// 1. 01_workbench_light.png
	if !tt.HasText("Gemini Neon") || !tt.HasText("超高") || !tt.HasText("PERF") || !tt.HasText("astrorder") {
		t.Fatalf("snapshot 01 missing expected workbench elements, texts=%v", tt.Texts())
	}
	saveSnapshotPNG(t, snapDir, "01_workbench_light.png", tt.Image())

	// 2. 02_workbench_dark.png
	st.SetDark(true)
	tt.Frame()
	tt.Frame()
	saveSnapshotPNG(t, snapDir, "02_workbench_dark.png", tt.Image())

	// Return to Light mode for overlays & Sidecar inspection.
	st.SetDark(false)
	tt.Frame()
	tt.Frame()

	// 3. 03_slash_picker.png (Left-aligned Braun `/` command picker open above composer)
	slashSources := state.PickerSources{
		Commands: []api.AgentCommand{
			{Name: "review", Description: "审查当前分支全部变更并输出风险清单", Kind: "质量"},
			{Name: "plan", Description: "生成分阶段架构与实施计划", Kind: "架构"},
			{Name: "diff", Description: "汇总工作区 Git 差异并在工作台打开", Kind: "工作区"},
			{Name: "compact", Description: "压缩历史上下文并保留关键决策", Kind: "会话"},
			{Name: "model", Description: "快速切换当前会话模型与推理强度", Kind: "配置"},
			{Name: "clear", Description: "清空当前会话视图并开始新一轮对话", Kind: "会话"},
		},
	}
	st.Update(func(s *state.State) {
		s.Composer.Input = "/"
		s.Picker.UpdateFromInput("/", slashSources)
	})
	tt.Frame()
	tt.Frame()
	if !tt.HasText("命令面板 · /") || !tt.HasText("/review") {
		t.Fatalf("snapshot 03 missing slash picker, texts=%v", tt.Texts())
	}
	saveSnapshotPNG(t, snapDir, "03_slash_picker.png", tt.Image())

	// Close picker & clear input before Draft Shelf popover.
	st.Update(func(s *state.State) {
		s.Composer.Input = ""
		s.Picker.Close()
	})
	tt.Frame()

	// 4. 04_draft_shelf_popover.png (Draft Shelf popover open above composer)
	st.Update(func(s *state.State) {
		s.Composer.ActivePopover = "draft"
		s.Drafts.OpenPopover()
	})
	tt.Frame()
	tt.Frame()
	if !tt.HasText("项目草稿箱 · astrorder") {
		t.Fatalf("snapshot 04 missing draft shelf popover, texts=%v", tt.Texts())
	}
	saveSnapshotPNG(t, snapDir, "04_draft_shelf_popover.png", tt.Image())

	// 5. 05_model_effort_popover.png (Grouped Model selector popover open with quota badges)
	st.Update(func(s *state.State) {
		s.Drafts.ClosePopover()
		s.Composer.ActivePopover = "model"
	})
	tt.Frame()
	tt.Frame()
	if !tt.HasText("选择模型") || !tt.HasText("余82%") || !tt.HasText("余18%") {
		t.Fatalf("snapshot 05 missing grouped model popover, texts=%v", tt.Texts())
	}
	saveSnapshotPNG(t, snapDir, "05_model_effort_popover.png", tt.Image())

	// Close popovers.
	st.Update(func(s *state.State) {
		s.Composer.ActivePopover = ""
	})
	tt.Frame()

	// 6. 06_sidecar_diff.png (Right Sidecar open on 变更 tab with ui/editor Diff Viewer)
	st.OpenSidecar(state.SidecarChanges)
	st.SetSidecarWidth(460)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("feat/mygo-native") || !tt.HasText("变更") {
		t.Fatalf("snapshot 06 missing sidecar diff view, texts=%v", tt.Texts())
	}
	// Verify composer width adapted smoothly beside Sidecar without overflow.
	wantReading := 1440 - theme.NavRailWidth - theme.SidebarWidth - 460 - theme.ReadingGutter
	if wDiff := math.Abs(float64(theme.ReadingWidth(1440-theme.NavRailWidth-theme.SidebarWidth-460) - wantReading)); wDiff > 1.0 {
		t.Fatalf("unexpected responsive reading width calculation")
	}
	saveSnapshotPNG(t, snapDir, "06_sidecar_diff.png", tt.Image())

	// 7. 07_lightbox.png (Full-viewport Lightbox overlay open)
	chartPNG := makeShowcaseChartPNG(t)
	st.OpenLightbox([]state.LightboxImage{
		{
			Name:    "astrorder-m1-benchmark.png",
			URL:     "https://astrorder.local/attachments/astrorder-m1-benchmark.png",
			Caption: "星序 M1 原生 Direct3D 11 vs WASM vs WebView2 帧耗时与内存对比",
			Bytes:   chartPNG,
		},
		{
			Name:    "braun-et66-layout-spec.png",
			URL:     "https://astrorder.local/attachments/braun-et66-layout-spec.png",
			Caption: "Braun ET66 1280px 居中阅读宽度规范图",
			Bytes:   chartPNG,
		},
	}, 0)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("astrorder-m1-benchmark.png") || !tt.HasText("1 / 2") {
		t.Fatalf("snapshot 07 missing lightbox chrome, texts=%v", tt.Texts())
	}
	saveSnapshotPNG(t, snapDir, "07_lightbox.png", tt.Image())
	assertCleanShellReactivity(t, tt)
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}
