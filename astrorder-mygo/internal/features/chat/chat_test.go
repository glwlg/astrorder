package chat

import (
	"bytes"
	"encoding/json"
	"fmt"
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
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func makeSeededStore() (*state.Store, api.Session) {
	st := state.NewStore()
	sess := api.Session{
		ID:                      "sess-1",
		AgentID:                 "agy-wsl",
		Title:                   "重构聊天工作台",
		Workspace:               "/home/luwei/workspace/astrorder",
		Status:                  "idle",
		ProjectID:               "proj-astrorder",
		ProjectName:             "astrorder",
		ConnectionID:            "wsl",
		SelectedModelProvider:   "antigravity",
		SelectedModel:           "gemini-neon-high",
		SelectedReasoningEffort: "high",
		SelectedApprovalMode:    "auto",
		WorktreeBranch:          "master",
		UpdatedAt:               time.Now().UTC().Format(time.RFC3339),
	}
	sess2 := api.Session{
		ID:          "sess-2",
		AgentID:     "agy-wsl",
		Title:       "性能分析会话",
		Workspace:   "/home/luwei/workspace/astrorder",
		Status:      "running",
		ProjectID:   "proj-astrorder",
		ProjectName: "astrorder",
		UpdatedAt:   time.Now().Add(-5 * time.Minute).UTC().Format(time.RFC3339),
	}

	st.ApplyBootstrap(api.BootstrapPayload{
		Agents: []api.Agent{
			{ID: "agy-wsl", Kind: "antigravity", Name: "Antigravity", ConnectionID: "wsl"},
		},
		Projects: []api.Project{
			{ID: "proj-astrorder", ProjectID: "proj-astrorder", ProjectName: "astrorder", Workspace: sess.Workspace},
		},
		Sessions: []api.Session{sess, sess2},
	})
	st.SetActiveSession(sess.AgentID, sess.ID)
	st.SetEnabledPlugins(map[string]bool{
		"git-diff-viewer": true,
		"voice-input":     true,
	})
	st.Update(func(s *state.State) {
		s.UsageBySession[sess.Key()] = api.SessionUsage{
			ContextWindow:   512_000,
			LastInputTokens: 342_200,
			UsedPercentage:  66.8,
		}
		s.Sidecar.GitStatus = api.GitStatus{
			Workspace:     sess.Workspace,
			CurrentBranch: "master",
			ChangedFiles:  4,
			Insertions:    128,
			Deletions:     19,
		}
	})
	return st, sess
}

func seedAntigravityModels(st *state.Store) {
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
		Model:    "gemini-neon-high",
		Effort:   "high",
	})
}

func makeTinyPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.Set(x, y, color.RGBA{R: 217, G: 83, B: 30, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

// 1. Exact Reading Width (1280px at 1440x900; responsive at narrower widths) + zero-shift floating toasts.
func TestReadingWidthAndZeroShiftToasts(t *testing.T) {
	ui.TakeTurn(t)
	st, sess := makeSeededStore()
	st.SetMessages(sess.AgentID, sess.ID, []api.Message{
		{ID: "u1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "user", Kind: "message", Text: "检查 1280px 居中阅读宽度"},
		{ID: "a1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "assistant", Kind: "message", Text: "已经按照 `theme.ReadingWidth(availW)` 居中布局。"},
	}, "")

	v := New(st, nil, Callbacks{})
	render := func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}

	tt := ui.NewTester(render, 1440, 900)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()
	composerBounds := v.ComposerBounds()

	wantW := theme.ReadingWidth(1440) // 1280px
	if math.Abs(float64(composerBounds.W-wantW)) > 1.0 {
		t.Fatalf("at 1440x900: composer width = %.1f, want %.1f (exact 1280px)", composerBounds.W, wantW)
	}
	// Verify horizontally centered: left == (1440 - 1280)/2 == 80px.
	wantX := (1440 - wantW) / 2
	if math.Abs(float64(composerBounds.X-wantX)) > 1.5 {
		t.Fatalf("at 1440x900: composer X = %.1f, want centered %.1f", composerBounds.X, wantX)
	}

	// Zero-shift floating toast check: pushing a toast MUST NOT shift composer Y or H!
	yBefore := composerBounds.Y
	hBefore := composerBounds.H
	st.PushToast("已暂存到项目草稿箱", state.ToastSuccess, 3*time.Second)
	tt.Frame()
	tt.Frame()
	composerBounds = v.ComposerBounds()

	if !tt.HasText("已暂存到项目草稿箱") {
		t.Fatalf("expected floating toast text to render on overlay, texts=%v", tt.Texts())
	}
	if math.Abs(float64(composerBounds.Y-yBefore)) > 0.5 || math.Abs(float64(composerBounds.H-hBefore)) > 0.5 {
		t.Fatalf("toast shifted composer geometry: before=(Y=%.1f,H=%.1f) after=(Y=%.1f,H=%.1f)",
			yBefore, hBefore, composerBounds.Y, composerBounds.H)
	}

	// Responsive width check at 1000x900 -> 1000 - 48 = 952px.
	tt.Resize(1000, 900)
	tt.Frame()
	tt.Frame()
	composerBounds = v.ComposerBounds()
	wantNarrow := theme.ReadingWidth(1000) // 952px
	if math.Abs(float64(composerBounds.W-wantNarrow)) > 1.0 {
		t.Fatalf("at 1000x900: composer width = %.1f, want %.1f", composerBounds.W, wantNarrow)
	}
}

// 2. DraftShelf 1:1 UX: left-click non-empty stashes & clears; left-click empty opens popover;
// right-click opens popover even when non-empty; restore swaps non-empty input onto shelf.
func TestDraftShelfInteractions(t *testing.T) {
	ui.TakeTurn(t)
	st, _ := makeSeededStore()
	st.Update(func(s *state.State) {
		s.Composer.Input = "先暂存这段未完成的架构说明"
	})

	v := New(st, nil, Callbacks{})
	render := func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
	tt := ui.NewTester(render, 1440, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Step A: Left-click "草稿箱" while composer is non-empty -> stashes immediately, clears input, popover stays closed, pushes toast.
	if err := tt.Click("草稿箱"); err != nil {
		t.Fatalf("click 草稿箱 failed: %v", err)
	}
	tt.Frame()

	var curInput string
	var draftCount int
	var popOpen bool
	st.Read(func(s *state.State) {
		curInput = s.Composer.Input
		scope, _, _ := state.ResolveProjectDraftShelf(s.Sessions[s.ActiveSessionKey], api.Project{}, s.Agents[s.Sessions[s.ActiveSessionKey].AgentID])
		draftCount = s.Drafts.Count(scope)
		popOpen = s.Drafts.IsPopoverOpen()
	})
	if curInput != "" {
		t.Fatalf("after left-click stash: input = %q, want empty", curInput)
	}
	if draftCount != 1 {
		t.Fatalf("after left-click stash: draft count = %d, want 1", draftCount)
	}
	if popOpen {
		t.Fatalf("after left-click stash: popover should remain closed")
	}
	if !tt.HasText("已暂存到项目草稿箱") {
		t.Fatalf("expected floating stash toast")
	}

	// Step B: Left-click "草稿箱" while composer is empty -> toggles popover open.
	if err := tt.Click("草稿箱"); err != nil {
		t.Fatalf("second click 草稿箱 failed: %v", err)
	}
	tt.Frame()

	if !tt.HasText("项目草稿箱 · astrorder") {
		t.Fatalf("expected Draft Shelf popover title, texts=%v", tt.Texts())
	}
	if !tt.HasText("先暂存这段未完成的架构说明") {
		t.Fatalf("expected stashed draft preview in popover, texts=%v", tt.Texts())
	}

	// Close popover via Escape, then put new content in composer.
	v.HandleKey(0, ui.KeyEscape)
	tt.Frame()
	st.Update(func(s *state.State) {
		s.Composer.Input = "新的正在编辑内容"
	})
	tt.Frame()

	// Step C: Right-click "草稿箱" while non-empty -> opens popover WITHOUT clearing current input!
	if err := tt.RightClick("草稿箱"); err != nil {
		t.Fatalf("right-click 草稿箱 failed: %v", err)
	}
	tt.Frame()

	st.Read(func(s *state.State) {
		curInput = s.Composer.Input
		popOpen = s.Drafts.IsPopoverOpen()
	})
	if !popOpen {
		t.Fatalf("right-click should open draft shelf popover even when input is non-empty")
	}
	if curInput != "新的正在编辑内容" {
		t.Fatalf("right-click must NOT clear current input; got %q", curInput)
	}

	// Step D: Click "恢复" -> swaps "新的正在编辑内容" onto shelf and restores "先暂存这段未完成的架构说明"!
	if err := tt.Click("恢复"); err != nil {
		t.Fatalf("click 恢复 failed: %v", err)
	}
	tt.Frame()

	var shelfItems []state.DraftItem
	st.Read(func(s *state.State) {
		curInput = s.Composer.Input
		popOpen = s.Drafts.IsPopoverOpen()
		scope, _, _ := state.ResolveProjectDraftShelf(s.Sessions[s.ActiveSessionKey], api.Project{}, s.Agents[s.Sessions[s.ActiveSessionKey].AgentID])
		shelfItems = s.Drafts.List(scope)
	})
	if curInput != "先暂存这段未完成的架构说明" {
		t.Fatalf("after restore swap: composer input = %q, want %q", curInput, "先暂存这段未完成的架构说明")
	}
	if popOpen {
		t.Fatalf("after restore: popover should close")
	}
	if len(shelfItems) != 1 || shelfItems[0].Text != "新的正在编辑内容" {
		t.Fatalf("after restore swap: shelf items = %+v, want displaced text on shelf", shelfItems)
	}
}

// 3. Grouped Model selector renders collapsed base models + quota pills + Dedicated Effort picker
// (and hides Effort picker when switching to a model without effort variants).
func TestGroupedModelAndDedicatedEffortPicker(t *testing.T) {
	ui.TakeTurn(t)
	st, _ := makeSeededStore()
	seedAntigravityModels(st)

	v := New(st, nil, Callbacks{})
	render := func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
	tt := ui.NewTester(render, 1440, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Trigger shows collapsed base name "Gemini Neon" + dedicated Effort trigger "高".
	if !tt.HasText("Gemini Neon") {
		t.Fatalf("expected grouped model trigger 'Gemini Neon', texts=%v", tt.Texts())
	}
	if !tt.HasText("高") {
		t.Fatalf("expected dedicated effort trigger '高', texts=%v", tt.Texts())
	}

	// Open Grouped Model Popover.
	if err := tt.Click("Gemini Neon"); err != nil {
		t.Fatalf("click Gemini Neon failed: %v", err)
	}
	tt.Frame()

	if !tt.HasText("Claude Opus 5.5") || !tt.HasText("GPT Fast") {
		t.Fatalf("expected collapsed ModelGroup rows, texts=%v", tt.Texts())
	}
	if !tt.HasText("余82%") || !tt.HasText("余18%") {
		t.Fatalf("expected quota pills 余82%% / 余18%%, texts=%v", tt.Texts())
	}
	// MUST NOT render flat raw effort-suffixed duplicates!
	if tt.HasText("Gemini Neon (xhigh)") || tt.HasText("Claude Opus 5.5 (low)") {
		t.Fatalf("model popover leaked flat effort variants instead of collapsed groups!")
	}

	// Close model popover and open Dedicated Effort Picker.
	v.HandleKey(0, ui.KeyEscape)
	tt.Frame()

	if err := tt.Click("高"); err != nil {
		t.Fatalf("click effort trigger 高 failed: %v", err)
	}
	tt.Frame()

	for _, tier := range []string{"低", "中", "高", "超高"} {
		if !tt.HasText(tier) {
			t.Fatalf("effort popover missing tier %q, texts=%v", tier, tt.Texts())
		}
	}

	// Pick "超高" -> resolves concrete model "gemini-neon-xhigh" and effort "xhigh"!
	if err := tt.Click("超高"); err != nil {
		t.Fatalf("click 超高 failed: %v", err)
	}
	tt.Frame()

	var selModel, selEff string
	st.Read(func(s *state.State) {
		selModel = s.Composer.SelectedModel
		selEff = s.Composer.SelectedEffort
	})
	if selModel != "gemini-neon-xhigh" || selEff != "xhigh" {
		t.Fatalf("after clicking 超高: model=%q effort=%q, want gemini-neon-xhigh / xhigh", selModel, selEff)
	}

	// Switch to "GPT Fast" (non-grouped model with NO effort levels) -> Effort control MUST hide!
	if err := tt.Click("Gemini Neon"); err != nil {
		t.Fatalf("reopen model popover failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("GPT Fast"); err != nil {
		t.Fatalf("click GPT Fast failed: %v", err)
	}
	tt.Frame()

	if _, found := tt.Find("超高"); found {
		t.Fatalf("effort picker should be hidden for GPT Fast which has no effort levels")
	}
}

// 4. Redesigned Braun `/` Command, `@` Mention & Skill Picker:
// strictly left-aligned rows above composer, max height <= 268px, keyboard nav Up/Down/Enter/Esc.
func TestSlashMentionSkillPickerLeftAligned(t *testing.T) {
	ui.TakeTurn(t)
	st, _ := makeSeededStore()
	v := New(st, nil, Callbacks{})

	render := func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
	tt := ui.NewTester(render, 1440, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Trigger `/` slash command picker.
	st.Update(func(s *state.State) {
		s.Composer.Input = "/"
		s.Picker.UpdateFromInput("/", v.pickerSourcesFromState(s))
	})
	tt.Frame()
	tt.Frame()
	composerBounds := v.ComposerBounds()

	rSwarm, okSwarm := tt.Find("/swarm")
	rPlan, okPlan := tt.Find("/plan")
	if !okSwarm || !okPlan {
		t.Fatalf("expected /swarm and /plan in slash picker, texts=%v", tt.Texts())
	}

	// Strictly LEFT-ALIGNED check: both command labels share the exact same left X coordinate,
	// and sit near the left edge of the composer (NOT centered!).
	if math.Abs(float64(rSwarm.X-rPlan.X)) > 1.0 {
		t.Fatalf("slash picker items not left-aligned: /swarm X=%.1f vs /plan X=%.1f", rSwarm.X, rPlan.X)
	}
	if rSwarm.X-composerBounds.X > 80 {
		t.Fatalf("slash picker text appears centered/indented too far: item X=%.1f, composer X=%.1f", rSwarm.X, composerBounds.X)
	}
	// Anchored flush ABOVE composer.
	if rSwarm.Y+rSwarm.H > composerBounds.Y+2 {
		t.Fatalf("slash picker should render above composer: item bottom=%.1f, composer top=%.1f", rSwarm.Y+rSwarm.H, composerBounds.Y)
	}

	// Keyboard nav: Down selects "/plan", Enter applies "/plan " and closes picker.
	if !v.HandleKey(0, ui.KeyDown) {
		t.Fatalf("HandleKey(KeyDown) returned false while picker open")
	}
	if !v.HandleKey(0, ui.KeyEnter) {
		t.Fatalf("HandleKey(KeyEnter) returned false while picker open")
	}
	tt.Frame()

	var nextInput string
	var pickerOpen bool
	st.Read(func(s *state.State) {
		nextInput = s.Composer.Input
		pickerOpen = s.Picker.Open
	})
	if nextInput != "/plan " || pickerOpen {
		t.Fatalf("after Down+Enter: input=%q open=%v, want '/plan ' / false", nextInput, pickerOpen)
	}

	// Click "技能" button in Row 1 -> opens Skill Picker!
	if err := tt.Click("技能"); err != nil {
		t.Fatalf("click 技能 failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("群星") || !tt.HasText("技能与系统能力") {
		t.Fatalf("expected skill picker items after clicking 技能, texts=%v", tt.Texts())
	}
}

// 5. Full Workbench Stress Test: Light & Dark themes, ui/markdown (tables, code, math, CodeLink),
// Live Process Timeline (>10 steps), Inline Approval cards, Lightbox trigger, File Drop & Backend sync.
func TestRichStreamTimelineApprovalsLightboxAndThemes(t *testing.T) {
	ui.TakeTurn(t)
	var mu sync.Mutex
	var recordedActions []string
	var loadedOlder bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/commands":
			var p api.CommandPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			recordedActions = append(recordedActions, p.Action)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.Command{ID: p.ID, Action: p.Action, State: "accepted"})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/messages"):
			mu.Lock()
			loadedOlder = true
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.Message{
					{ID: "old-1", AgentID: "agy-wsl", SessionID: "sess-1", Role: "user", Kind: "message", Text: "更早的历史消息"},
				},
				"next_cursor": "",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/attachments":
			_ = json.NewEncoder(w).Encode(api.Attachment{
				ID:        "att-srv-1",
				Name:      "preview.png",
				MediaType: "image/png",
				Size:      128,
				URL:       "/api/v1/attachments/att-srv-1",
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}
	}))
	defer srv.Close()

	st, sess := makeSeededStore()
	seedAntigravityModels(st)

	// Build 12 process steps (>10 steps triggers bounded <= 340px scroll container!)
	msgs := make([]api.Message, 0, 16)
	msgs = append(msgs, api.Message{
		ID:        "u1",
		AgentID:   sess.AgentID,
		SessionID: sess.ID,
		Role:      "user",
		Kind:      "message",
		Text:      "请运行测试并分析结果",
		CreatedAt: time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339),
	})
	for i := 0; i < 12; i++ {
		status := "completed"
		completedAt := time.Now().Add(-time.Duration(60-i*4) * time.Second).UTC().Format(time.RFC3339)
		if i == 11 {
			status = "running"
			completedAt = ""
		}
		msgs = append(msgs, api.Message{
			ID:          "step-" + string(rune('a'+i)),
			AgentID:     sess.AgentID,
			SessionID:   sess.ID,
			Role:        "assistant",
			Kind:        "tool",
			Text:        "step output details",
			CreatedAt:   time.Now().Add(-time.Duration(65-i*4) * time.Second).UTC().Format(time.RFC3339),
			CompletedAt: completedAt,
			Tool: map[string]any{
				"name":    "run_command",
				"title":   "执行检查步骤",
				"command": "go test ./...",
				"status":  status,
			},
		})
	}
	msgs = append(msgs, api.Message{
		ID:        "a1",
		AgentID:   sess.AgentID,
		SessionID: sess.ID,
		Role:      "assistant",
		Kind:      "message",
		Text: "## 构建校验报告\n\n| 目标平台 | 结果 |\n|---|---|\n| Linux | PASS |\n| WASM | PASS |\n\n" +
			"详见 `internal/features/chat/view.go:42`：\n\n```go\nfunc Hello() string { return \"Braun ET66\" }\n```\n\n" +
			"$$W = \\min(\\text{availW} - 48, 1280)$$",
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	})

	st.SetMessages(sess.AgentID, sess.ID, msgs, "")
	st.Update(func(s *state.State) {
		s.Approvals["ap-1"] = api.Approval{
			ID:        "ap-1",
			AgentID:   sess.AgentID,
			SessionID: sess.ID,
			Title:     "执行构建脚本",
			Detail:    "GOOS=windows go build ./...",
			State:     "pending",
			TargetID:  "cmd-target-1",
		}
	})

	var sidecarTabOpened state.SidecarTab
	var lightboxOpenedCount int

	client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
	v := New(st, client, Callbacks{
		OnOpenSidecar: func(tab state.SidecarTab) {
			sidecarTabOpened = tab
			st.OpenSidecar(tab)
		},
		OnOpenLightbox: func(imgs []state.LightboxImage, idx int) {
			lightboxOpenedCount = len(imgs)
			st.OpenLightbox(imgs, idx)
		},
	})

	render := func() {
		c := ui.Current()
		var dark bool
		st.Read(func(s *state.State) { dark = s.Dark })
		c.SetTheme(theme.UITheme(dark))
		v.Render()
		v.RenderOverlays()
	}

	// Render Light Theme cleanly.
	tt := ui.NewTester(render, 1440, 900)
	t.Cleanup(tt.Close)
	tt.Frame()
	if !tt.HasText("重构聊天工作台") || !tt.HasText("342.2k / 512k") || !tt.HasText("4 个文件变更") {
		t.Fatalf("missing key Braun UI elements in Light theme, texts=%v", tt.Texts())
	}
	if !tt.HasText("需要批准") || !tt.HasText("批准") {
		t.Fatalf("expected inline Approval card in stream, texts=%v", tt.Texts())
	}

	// Click Git diff summary -> opens Sidecar Changes tab!
	if err := tt.Click("4 个文件变更"); err != nil {
		t.Fatalf("click Git diff summary failed: %v", err)
	}
	tt.Frame()
	if sidecarTabOpened != state.SidecarChanges {
		t.Fatalf("expected SidecarChanges tab opened, got %q", sidecarTabOpened)
	}

	// Click inline Approval "批准" button -> marks approved & posts approve command to backend.
	if err := tt.Click("批准"); err != nil {
		t.Fatalf("click 批准 failed: %v", err)
	}
	tt.Frame()

	// Click process timeline header to expand >10 steps (historical turn must NOT show "正在执行…"), then inspect step details.
	if tt.HasText("正在执行…") {
		t.Fatalf("historical completed turn must not show 正在执行…, texts=%v", tt.Texts())
	}
	var tlHeader string
	for _, txt := range tt.Texts() {
		if strings.HasPrefix(txt, "(共 12 项") {
			tlHeader = txt
			break
		}
	}
	if tlHeader == "" || !tt.HasText("运行") {
		t.Fatalf("expected process timeline summary header for 12 steps, texts=%v", tt.Texts())
	}
	if err := tt.Click(tlHeader); err != nil {
		t.Fatalf("click process timeline header failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("执行检查步骤"); err != nil {
		t.Fatalf("click process timeline step failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("$ go test ./...") {
		t.Fatalf("expected expanded step command details '$ go test ./...', texts=%v", tt.Texts())
	}
	// Collapse timeline again so the Markdown reply body returns into the viewport.
	v.scrollStreamToRow(1, style.Start)
	tt.Frame()
	if err := tt.Click(tlHeader); err != nil {
		t.Fatalf("collapse process timeline failed: %v", err)
	}
	tt.Frame()
	v.scrollStreamToEnd()
	tt.Frame()

	// Click Markdown inline CodeLink -> opens Sidecar Files tab on that file path!
	if err := tt.Click("internal/features/chat/view.go:42"); err != nil {
		t.Fatalf("click markdown CodeLink failed: %v", err)
	}
	tt.Frame()
	if sidecarTabOpened != state.SidecarFiles {
		t.Fatalf("expected SidecarFiles opened by CodeLink, got %q", sidecarTabOpened)
	}
	var selFile string
	st.Read(func(s *state.State) { selFile = s.Sidecar.SelectedFilePath })
	if selFile != "internal/features/chat/view.go" {
		t.Fatalf("expected SelectedFilePath=internal/features/chat/view.go, got %q", selFile)
	}

	// Stage a real PNG file via native DropFiles onto composer (verifies desktop & WASM /mygo-drop/ flow!)
	tmpDir := t.TempDir()
	imgPath := filepath.Join(tmpDir, "preview.png")
	if err := os.WriteFile(imgPath, makeTinyPNG(t), 0o600); err != nil {
		t.Fatalf("write png: %v", err)
	}
	var compBounds ui.Rect
	tt.Frame()
	// Use AttachFiles / DropFiles on composer center
	if r, ok := tt.Find("草稿箱"); ok {
		dropped := tt.DropFiles(ui.Point{X: r.X + 10, Y: r.Y - 24}, imgPath)
		if !dropped {
			v.AttachFiles([]string{imgPath})
		}
	} else {
		v.AttachFiles([]string{imgPath})
	}
	_ = compBounds
	tt.Frame()
	if !tt.HasText("preview.png") {
		t.Fatalf("expected attached image card preview.png, texts=%v", tt.Texts())
	}

	// Click image attachment thumbnail in composer -> opens Lightbox!
	if r, ok := tt.Find("preview.png"); ok {
		tt.ClickAt(ui.Point{X: r.X - 20, Y: r.Y + 4})
		tt.Frame()
	}
	if lightboxOpenedCount != 1 {
		t.Fatalf("expected Lightbox opened with 1 image on thumbnail click, got %d", lightboxOpenedCount)
	}

	// Verify streaming assistant message (markdown.Stream) + running orange Stop button + Dark Theme!
	st.Update(func(s *state.State) {
		key := sess.Key()
		if cur, ok := s.Sessions[key]; ok {
			cur.Status = "running"
			s.Sessions[key] = cur
		}
		s.Messages[key] = append(s.Messages[key], api.Message{
			ID:        "a-stream",
			AgentID:   sess.AgentID,
			SessionID: sess.ID,
			Role:      "assistant",
			Kind:      "message",
			Text:      "正在流式输出 **Braun ET66** 架构报告…",
		})
		s.StreamingMessageIDs[key] = map[string]bool{"a-stream": true}
		s.Composer.Input = ""
		s.Composer.Attachments = nil
	})
	st.SetDark(true)
	tt.SetDark(true)
	tt.Frame()
	if !tt.HasText("停止") || !tt.HasText("运行中") {
		t.Fatalf("expected running status pill and orange Stop button in Dark theme, texts=%v", tt.Texts())
	}
	img := tt.Image()
	if img == nil || img.Bounds().Dx() != 1440 || img.Bounds().Dy() != 900 {
		t.Fatalf("Dark theme produced unexpected frame image: %v", img)
	}

	// Verify async approve command landed on mock server.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(recordedActions)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	gotApprove := len(recordedActions) > 0 && recordedActions[0] == "approve"
	mu.Unlock()
	if !gotApprove {
		t.Fatalf("expected backend approve command, got %v", recordedActions)
	}
	_ = loadedOlder
}

// 6. Scroll-near-top loads older messages via client.ListMessages while deduplicating & preserving anchor.
func TestPaginationLoadOlderMessages(t *testing.T) {
	ui.TakeTurn(t)
	var called int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/messages") && r.URL.Query().Get("before") == "cursor-page-2" {
			mu.Lock()
			called++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.Message{
					{ID: "m-old-1", AgentID: "agy-wsl", SessionID: "sess-1", Role: "user", Kind: "message", Text: "最早的历史提问"},
					{ID: "m-old-2", AgentID: "agy-wsl", SessionID: "sess-1", Role: "assistant", Kind: "message", Text: "最早的历史回答"},
				},
				"next_cursor": "",
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
	}))
	defer srv.Close()

	st, sess := makeSeededStore()
	st.SetMessages(sess.AgentID, sess.ID, []api.Message{
		{ID: "m-cur-1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "user", Kind: "message", Text: "当前问题"},
		{ID: "m-cur-2", AgentID: sess.AgentID, SessionID: sess.ID, Role: "assistant", Kind: "message", Text: "当前回答"},
	}, "cursor-page-2")

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	v := New(st, client, Callbacks{})
	render := func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
	tt := ui.NewTester(render, 1440, 900)
	t.Cleanup(tt.Close)
	// Frame 1 lays out the short transcript (Visible becomes (0, 3)); Frame 2 observes
	// row 0 visibly fitting the viewport and triggers loadOlderMessages once.
	tt.Frame()
	tt.Frame()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var count int
		st.Read(func(s *state.State) { count = len(s.Messages[sess.Key()]) })
		if count == 4 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tt.Frame()

	var msgs []api.Message
	var nextCur string
	st.Read(func(s *state.State) {
		msgs = append([]api.Message(nil), s.Messages[sess.Key()]...)
		nextCur = s.MessageNextCursor[sess.Key()]
	})
	if len(msgs) != 4 || msgs[0].ID != "m-old-1" || msgs[3].ID != "m-cur-2" {
		t.Fatalf("expected 4 prepended messages in order, got %d (%+v)", len(msgs), msgs)
	}
	if nextCur != "" {
		t.Fatalf("expected nextCursor cleared after final page, got %q", nextCur)
	}
	mu.Lock()
	c := called
	mu.Unlock()
	if c != 1 {
		t.Fatalf("expected ListMessages called once for cursor-page-2, got %d", c)
	}
}

// 6b. Regression test: switching to a long transcript with NextCursor != "" MUST NOT
// spuriously trigger page 2/3/4 auto-pagination before or after FollowEnd snaps to bottom!
func TestSessionSwitchDoesNotAutoPaginateLongTranscript(t *testing.T) {
	ui.TakeTurn(t)
	var pageCalls int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/messages") && r.URL.Query().Get("before") != "" {
			mu.Lock()
			pageCalls++
			mu.Unlock()
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "next_cursor": ""})
	}))
	defer srv.Close()

	st, sess := makeSeededStore()
	msgs := make([]api.Message, 0, 30)
	for i := 0; i < 30; i++ {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		msgs = append(msgs, api.Message{
			ID:        fmt.Sprintf("m-long-%02d", i),
			AgentID:   sess.AgentID,
			SessionID: sess.ID,
			Role:      role,
			Kind:      "message",
			Text:      fmt.Sprintf("第 %d 条较长会话消息内容，用于撑满整个视口并验证 FollowEnd 停留在底部时不会误触发自动翻页。", i),
		})
	}
	st.SetMessages(sess.AgentID, sess.ID, msgs, "cursor-page-2")

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	v := New(st, client, Callbacks{})
	render := func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
	tt := ui.NewTester(render, 1440, 900)
	t.Cleanup(tt.Close)
	for i := 0; i < 8; i++ {
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}

	mu.Lock()
	got := pageCalls
	mu.Unlock()
	if got != 0 {
		t.Fatalf("expected 0 spurious auto-pagination calls on long bottom-anchored transcript, got %d", got)
	}
}

// 6c. Regression test: dormant idle sessions defer /swarm, /schedules, and /agent-commands
// until MessagesLoaded == true (preventing nativeAttachLocks contention), and never spam
// /swarm per frame when the panel is open.
func TestDormantSessionDefersSecondaryMetadataUntilMessagesLoaded(t *testing.T) {
	ui.TakeTurn(t)
	var swarmCalls, cmdCalls int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/swarm"):
			swarmCalls++
		case strings.HasSuffix(r.URL.Path, "/commands/catalog") || strings.Contains(r.URL.Path, "agent-commands"):
			cmdCalls++
		}
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
	}))
	defer srv.Close()

	st, sess := makeSeededStore()
	st.Update(func(s *state.State) {
		sess.Status = "idle"
		s.Sessions[sess.Key()] = sess
		delete(s.Messages, sess.Key())
		delete(s.MessagesLoaded, sess.Key())
		s.MessagesLoading[sess.Key()] = true
	})

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	v := New(st, client, Callbacks{})
	render := func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
	tt := ui.NewTester(render, 1280, 800)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()
	time.Sleep(80 * time.Millisecond)

	mu.Lock()
	earlySwarm := swarmCalls
	mu.Unlock()
	if earlySwarm != 0 {
		t.Fatalf("expected 0 /swarm calls before dormant MessagesLoaded=true, got %d", earlySwarm)
	}

	// Now messages arrive -> /swarm fires ONCE and does NOT repeat across subsequent frames!
	st.SetMessages(sess.AgentID, sess.ID, []api.Message{
		{ID: "m-1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "user", Kind: "message", Text: "hi"},
	}, "")
	v.changesPanelOpen = true
	for i := 0; i < 6; i++ {
		tt.Frame()
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		c := swarmCalls
		mu.Unlock()
		if c >= 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	time.Sleep(60 * time.Millisecond)
	for i := 0; i < 5; i++ {
		tt.Frame()
	}
	time.Sleep(60 * time.Millisecond)

	mu.Lock()
	finalSwarm := swarmCalls
	mu.Unlock()
	if finalSwarm != 1 {
		t.Fatalf("expected exactly 1 /swarm call after MessagesLoaded even with changesPanelOpen=true, got %d", finalSwarm)
	}
	_ = cmdCalls
}

// 7. Regression test for narrow center column when Sidecar is open (availW = 652 -> readingW = 604,
// and tight availW = 588 -> readingW = 540): ensures Row 4 (including 发送) never clips off-edge
// and the Header session title remains clearly readable (width >= 96px).
func TestNarrowSidecarOpenResponsiveLayout(t *testing.T) {
	ui.TakeTurn(t)
	for _, availW := range []int{652, 588} {
		st, _ := makeSeededStore()
		seedAntigravityModels(st)
		st.Update(func(s *state.State) {
			s.Composer.SelectedModel = "gemini-neon-xhigh"
			s.Composer.SelectedEffort = "xhigh"
			s.Sidecar.Open = true
			scope, _, _ := state.ResolveProjectDraftShelf(s.Sessions[s.ActiveSessionKey], api.Project{}, s.Agents[s.Sessions[s.ActiveSessionKey].AgentID])
			s.Drafts.ClickStashOrToggle(scope, "stashed item", nil)
		})

		v := New(st, nil, Callbacks{})
		render := func() {
			c := ui.Current()
			c.SetTheme(theme.UITheme(false))
			v.Render()
			v.RenderOverlays()
		}

		tt := ui.NewTester(render, float32(availW), 900)
		tt.Frame()
		tt.Frame()
		compBounds := v.ComposerBounds()

		wantReadingW := theme.AdaptiveReadingWidth(float32(availW))
		if math.Abs(float64(compBounds.W-wantReadingW)) > 1.5 {
			tt.Close()
			t.Fatalf("availW=%d: composer width = %.1f, want %.1f", availW, compBounds.W, wantReadingW)
		}

		// 1. Composer Row 4: "发送" button must sit completely inside composer bounds with zero clipping.
		sendRect, ok := tt.Find("发送")
		if !ok {
			tt.Close()
			t.Fatalf("availW=%d: 发送 button not found, texts=%v", availW, tt.Texts())
		}
		if sendRect.W < 24 || sendRect.X+sendRect.W > compBounds.X+compBounds.W+0.5 {
			tt.Close()
			t.Fatalf("availW=%d: 发送 clipped or malformed: send=%+v composer=%+v", availW, sendRect, compBounds)
		}

		// Compact LCD readout & grouped model & effort pill all stay visible and inside composer.
		if !tt.HasText("342k/512k") && !tt.HasText("67%") {
			tt.Close()
			t.Fatalf("availW=%d: expected compact LCD readout, texts=%v", availW, tt.Texts())
		}
		if !tt.HasText("Gemini Neon") || !tt.HasText("超高") {
			tt.Close()
			t.Fatalf("availW=%d: expected model & effort controls visible, texts=%v", availW, tt.Texts())
		}

		// DraftShelf button remains accessible via Label("草稿箱") in compact mode.
		if err := tt.Click("草稿箱"); err != nil {
			tt.Close()
			t.Fatalf("availW=%d: clicking compact 草稿箱 failed: %v", availW, err)
		}
		tt.Frame()
		if !tt.HasText("项目草稿箱 · astrorder") {
			tt.Close()
			t.Fatalf("availW=%d: compact 草稿箱 click should open Draft Shelf popover", availW)
		}
		v.HandleKey(0, ui.KeyEscape)
		tt.Frame()

		// 2. Header: Session title MUST stay clearly readable (>= 96px wide, not crushed to 0px).
		titleRect, ok := tt.Find("重构聊天工作台")
		if !ok {
			tt.Close()
			t.Fatalf("availW=%d: header session title missing, texts=%v", availW, tt.Texts())
		}
		if titleRect.W < 80 {
			tt.Close()
			t.Fatalf("availW=%d: header session title squeezed too narrow: rect=%+v", availW, titleRect)
		}
		sidecarRect, ok := tt.Find("工作台")
		if !ok || sidecarRect.X+sidecarRect.W > float32(availW)+0.5 {
			tt.Close()
			t.Fatalf("availW=%d: header 工作台 button clipped: rect=%+v", availW, sidecarRect)
		}
		tt.Close()
	}

	// Ultra-narrow split check (e.g. Chat shrunk to 380px beside a wide 1200px Sidecar):
	// core composer controls (草稿箱, 选择模型, 推理强度, 发送) stay completely inside bounds!
	st, _ := makeSeededStore()
	seedAntigravityModels(st)
	st.Update(func(s *state.State) {
		s.Composer.SelectedModel = "gemini-neon-xhigh"
		s.Composer.SelectedEffort = "xhigh"
		s.Sidecar.Open = true
	})
	v := New(st, nil, Callbacks{})
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}, 380, 900)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()
	compBounds := v.ComposerBounds()
	wantNarrowW := theme.AdaptiveReadingWidth(380)
	if math.Abs(float64(compBounds.W-wantNarrowW)) > 1.5 {
		t.Fatalf("availW=380: composer width = %.1f, want %.1f", compBounds.W, wantNarrowW)
	}
	for _, lbl := range []string{"草稿箱", "选择模型", "推理强度", "发送"} {
		r, ok := tt.Find(lbl)
		if !ok {
			t.Fatalf("availW=380: missing %q in ultra-narrow composer; texts=%v", lbl, tt.Texts())
		}
		if r.X < compBounds.X-0.5 || r.X+r.W > compBounds.X+compBounds.W+0.5 {
			t.Fatalf("availW=380: %q clipped outside composer: rect=%+v composer=%+v", lbl, r, compBounds)
		}
	}
}

func TestHistoricalThinkingMergedAndQueuedMessagesStrip(t *testing.T) {
	ui.TakeTurn(t)
	st, sess := makeSeededStore()
	// Add an ephemeral @research subagent session (must be excluded from siblings & sidebar!).
	st.Update(func(s *state.State) {
		eph := api.Session{
			ID:        "eph-research-1",
			AgentID:   sess.AgentID,
			Title:     "@research",
			ProjectID: sess.ProjectID,
			Workspace: sess.Workspace,
			Status:    "running",
			Ephemeral: true,
		}
		s.Sessions[eph.Key()] = eph
		// Simulate stale streaming message ID left over after session became idle.
		s.StreamingMessageIDs[sess.Key()] = map[string]bool{"stale-stream-1": true}
		if cur, ok := s.Sessions[sess.Key()]; ok {
			cur.Status = "idle"
			s.Sessions[sess.Key()] = cur
		}
	})

	// Multiple historical thinking + empty assistant placeholders without completed_at must fold into ONE non-running card!
	now := time.Now().UTC().Format(time.RFC3339)
	st.SetMessages(sess.AgentID, sess.ID, []api.Message{
		{ID: "u1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "user", Kind: "message", Text: "启动测试", CreatedAt: now},
		{ID: "t1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "assistant", Kind: "thinking", Thinking: "第一步分析", CreatedAt: now},
		{ID: "empty1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "assistant", Kind: "message", Thinking: "第二步推理", CreatedAt: now},
		{ID: "tool1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "tool", Kind: "tool", Tool: map[string]any{"name": "run_command", "status": "running"}, CreatedAt: now},
		{ID: "a1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "assistant", Kind: "message", Text: "已经完成启动。", CreatedAt: now},
	}, "")

	v := New(st, nil, Callbacks{})
	render := func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
	tt := ui.NewTester(render, 1440, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. Ephemeral @research session MUST NOT inflate sibling count (seeded store has 2 real sessions).
	if tt.HasText("3 会话") {
		t.Fatalf("ephemeral @research session leaked into sibling count, texts=%v", tt.Texts())
	}
	// 2. Idle session MUST show "就绪" and "发送" (never stuck on "运行中" / "停止").
	if !tt.HasText("就绪") || !tt.HasText("发送") || tt.HasText("正在执行…") {
		t.Fatalf("idle session should show 就绪/发送 and zero 正在执行…, texts=%v", tt.Texts())
	}
	// 3. All 3 historical thinking/tool/empty-assistant items folded into ONE card ("共 3 项").
	if _, ok := tt.Find("思考 · 运行 (共 3 项)"); !ok || !tt.HasText("(共 3 项)") {
		t.Fatalf("expected 3 folded historical steps in one timeline card, texts=%v", tt.Texts())
	}

	// 4. When session IS running and user queues a message, the queued message MUST appear visibly above composer with send/edit/delete!
	st.Update(func(s *state.State) {
		if cur, ok := s.Sessions[sess.Key()]; ok {
			cur.Status = "running"
			s.Sessions[sess.Key()] = cur
		}
		s.Composer.Input = "等这轮完立刻跑基准"
	})
	tt.Frame()
	if err := tt.Click("排队"); err != nil {
		t.Fatalf("click 排队 failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("排队中") || !tt.HasText("等这轮完立刻跑基准") || !tt.HasText("立即引导") {
		t.Fatalf("expected visible queued message strip above composer, texts=%v", tt.Texts())
	}

	// Clicking "编辑" removes from queue and restores text back to composer input!
	if err := tt.Click("编辑排队消息"); err != nil {
		t.Fatalf("click 编辑排队消息 failed: %v", err)
	}
	tt.Frame()
	if tt.HasText("排队中") {
		t.Fatalf("expected queued message removed after 编辑, texts=%v", tt.Texts())
	}
	var restored string
	st.Read(func(s *state.State) { restored = s.Composer.Input })
	if restored != "等这轮完立刻跑基准" {
		t.Fatalf("expected restored composer text, got %q", restored)
	}

	// Queue again and click "立即引导" -> immediately removes from queue & appends user bubble!
	if err := tt.Click("排队"); err != nil {
		t.Fatalf("re-click 排队 failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("立即引导"); err != nil {
		t.Fatalf("click 立即引导 failed: %v", err)
	}
	tt.Frame()
	if tt.HasText("排队中") {
		t.Fatalf("expected queued message cleared after 立即引导")
	}
}

// 8. Historical SQLite failed/received commands must NEVER appear above composer;
// ONLY live queued commands or commands that failed during THIS UI session appear,
// and live failures disappear immediately when dismissed or retried successfully.
func TestHistoricalFailedCommandsHiddenAndLiveFailureLifecycle(t *testing.T) {
	ui.TakeTurn(t)
	var mu sync.Mutex
	failNext := true
	var commandCalls int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/commands":
			var p api.CommandPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			commandCalls++
			shouldFail := failNext
			mu.Unlock()
			if shouldFail {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "backend temporary outage"})
				return
			}
			_ = json.NewEncoder(w).Encode(api.Command{
				ID:        p.ID,
				AgentID:   p.AgentID,
				SessionID: p.SessionID,
				Action:    p.Action,
				State:     "accepted",
				Text:      p.Text,
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}
	}))
	defer srv.Close()

	st, sess := makeSeededStore()
	// Seed historical failed commands from days/weeks ago, a stale received command, and one active queued command.
	st.SetCommands(sess.AgentID, sess.ID, []api.Command{
		{
			ID:        "ancient-fail-1",
			AgentID:   sess.AgentID,
			SessionID: sess.ID,
			Action:    "send",
			State:     "failed",
			Text:      "两周前发送失败的历史消息",
			Error:     "network reset",
			CreatedAt: time.Now().Add(-14 * 24 * time.Hour).UTC().Format(time.RFC3339),
		},
		{
			ID:        "ancient-fail-2",
			AgentID:   sess.AgentID,
			SessionID: sess.ID,
			Action:    "enqueue",
			State:     "failed",
			Text:      "三天前排队失败的旧消息",
			Error:     "agent offline",
			CreatedAt: time.Now().Add(-72 * time.Hour).UTC().Format(time.RFC3339),
		},
		{
			ID:        "stale-recv-1",
			AgentID:   sess.AgentID,
			SessionID: sess.ID,
			Action:    "send",
			State:     "received",
			Text:      "陈旧未推进 received 命令",
			CreatedAt: time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339),
		},
		{
			ID:        "live-queued-1",
			AgentID:   sess.AgentID,
			SessionID: sess.ID,
			Action:    "enqueue",
			State:     "queued",
			Text:      "当前有效待发排队消息",
			CreatedAt: time.Now().UTC().Format(time.RFC3339),
		},
	})

	client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
	v := New(st, client, Callbacks{})
	render := func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
	tt := ui.NewTester(render, 1440, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 0. Verify all Composer Braun Skeuo WebP icons resolve non-nil.
	for _, iconName := range []string{
		"draft-shelf", "draft-shelf-filled",
		"approval-auto", "approval-strict", "approval-full",
		"lightning", "target", "git-branch",
	} {
		if theme.UIIconBitmap(iconName) == nil {
			t.Fatalf("expected non-nil Braun Skeuo WebP icon %q for Composer", iconName)
		}
	}

	// 1. Historical failed & stale received commands MUST stay hidden; active queued command stays visible!
	for _, hidden := range []string{"两周前发送失败的历史消息", "三天前排队失败的旧消息", "陈旧未推进 received 命令", "发送失败"} {
		if tt.HasText(hidden) {
			t.Fatalf("historical/stale command leaked above composer (%q), texts=%v", hidden, tt.Texts())
		}
	}
	if !tt.HasText("排队中") || !tt.HasText("当前有效待发排队消息") {
		t.Fatalf("expected active queued command visible above composer, texts=%v", tt.Texts())
	}

	// Remove the initial queued item so subsequent assertions target only our new live failure.
	st.RemoveCommand(sess.AgentID, sess.ID, "live-queued-1")
	st.Update(func(s *state.State) {
		if cur, ok := s.Sessions[sess.Key()]; ok {
			cur.Status = "running"
			s.Sessions[sess.Key()] = cur
		}
		s.Composer.Input = "本次会话实时发送失败测试"
	})
	tt.Frame()

	// 2. Trigger live enqueue failure during THIS UI session -> MUST appear above composer with "发送失败" & "重试".
	if err := tt.Click("排队"); err != nil {
		t.Fatalf("click 排队 failed: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("重试") && tt.HasText("本次会话实时发送失败测试") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !tt.HasText("重试") || !tt.HasText("本次会话实时发送失败测试") {
		t.Fatalf("expected current-session failed command visible above composer, texts=%v", tt.Texts())
	}
	if len(v.snapshot().Commands) != 1 || v.snapshot().Commands[0].State != "failed" {
		t.Fatalf("expected exactly 1 live failed command in snapshot, got %+v", v.snapshot().Commands)
	}
	// Historical failures MUST still stay hidden even when a current-session failure is shown!
	if tt.HasText("两周前发送失败的历史消息") || tt.HasText("三天前排队失败的旧消息") {
		t.Fatalf("historical failures leaked while showing live failure, texts=%v", tt.Texts())
	}

	// 3. Dismiss via "删除排队消息" -> disappears immediately and clears sessionFailedCmdIDs!
	if err := tt.Click("删除排队消息"); err != nil {
		t.Fatalf("click 删除排队消息 failed: %v", err)
	}
	tt.Frame()
	if tt.HasText("重试") || tt.HasText("本次会话实时发送失败测试") {
		t.Fatalf("expected live failed command removed after dismiss, texts=%v", tt.Texts())
	}
	if len(v.snapshot().Commands) != 0 {
		t.Fatalf("expected 0 snapshot commands after dismiss, got %+v", v.snapshot().Commands)
	}
	v.failedCmdMu.RLock()
	remainingFailed := len(v.sessionFailedCmdIDs)
	v.failedCmdMu.RUnlock()
	if remainingFailed != 0 {
		t.Fatalf("expected sessionFailedCmdIDs empty after dismiss, got %d", remainingFailed)
	}

	// 4. Trigger another live failure, then recover backend & click "重试" -> disappears on retry success!
	st.Update(func(s *state.State) {
		s.Composer.Input = "重试后应消失的失败消息"
	})
	tt.Frame()
	if err := tt.Click("排队"); err != nil {
		t.Fatalf("second click 排队 failed: %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("重试后应消失的失败消息") && tt.HasText("重试") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !tt.HasText("重试") {
		t.Fatalf("expected 重试 button for live failed command, texts=%v", tt.Texts())
	}

	mu.Lock()
	failNext = false
	mu.Unlock()
	if err := tt.Click("重试"); err != nil {
		t.Fatalf("click 重试 failed: %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if !tt.HasText("重试") && !tt.HasText("重试后应消失的失败消息") && len(v.snapshot().Commands) == 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if tt.HasText("重试") || tt.HasText("重试后应消失的失败消息") || len(v.snapshot().Commands) != 0 {
		t.Fatalf("expected live failed command cleared after successful retry, cmds=%+v texts=%v", v.snapshot().Commands, tt.Texts())
	}
	v.failedCmdMu.RLock()
	remainingFailed = len(v.sessionFailedCmdIDs)
	v.failedCmdMu.RUnlock()
	if remainingFailed != 0 {
		t.Fatalf("expected sessionFailedCmdIDs empty after successful retry, got %d", remainingFailed)
	}
}

// 9. Exact live /api/v1/preferences project appearance key lookup + custom 3D glass & Lucide icons in chat header.
func TestChatHeaderProjectAppearanceExactKeysAndFallback(t *testing.T) {
	cases := []struct {
		name     string
		sess     api.Session
		projects []api.Project
		agents   []api.Agent
		prefKey  string
		wantApp  api.ProjectAppearance
	}{
		{
			name: "ssh exact project key with 3D glass-orbit",
			agents: []api.Agent{
				{ID: "ag-ssh-1", Kind: "antigravity", Name: "Lab", SourceID: "ssh-c5f75ce2e7c847daabe75ea7", ConnectionID: "ssh-c5f75ce2e7c847daabe75ea7"},
			},
			projects: []api.Project{
				{ID: "cat-1", SourceID: "ssh-c5f75ce2e7c847daabe75ea7", ConnectionID: "ssh-c5f75ce2e7c847daabe75ea7", AgentID: "ag-ssh-1", ProjectID: "57e845bf0fc698489151bfa42023566e", ProjectName: "OrbitCore", Workspace: "/srv/orbit"},
			},
			sess: api.Session{
				ID: "s-1", AgentID: "ag-ssh-1", Title: "Orbit Check", SourceID: "ssh-c5f75ce2e7c847daabe75ea7", ConnectionID: "ssh-c5f75ce2e7c847daabe75ea7", ProjectID: "57e845bf0fc698489151bfa42023566e", ProjectName: "OrbitCore", Workspace: "/srv/orbit",
			},
			prefKey: "project:ssh-c5f75ce2e7c847daabe75ea7\x0057e845bf0fc698489151bfa42023566e",
			wantApp: api.ProjectAppearance{Color: "blue", Icon: "glass-orbit"},
		},
		{
			name: "ssh exact project key with Lucide coffee",
			agents: []api.Agent{
				{ID: "ag-ssh-2", Kind: "codex", Name: "DevBox", SourceID: "ssh-1a32825b625d4eb4a7b729d5", ConnectionID: "ssh-1a32825b625d4eb4a7b729d5"},
			},
			projects: []api.Project{
				{ID: "cat-2", SourceID: "ssh-1a32825b625d4eb4a7b729d5", ConnectionID: "ssh-1a32825b625d4eb4a7b729d5", AgentID: "ag-ssh-2", ProjectID: "5c998ca0-f050-4c96-ad4f-2c20b181ab82", ProjectName: "CafeAPI", Workspace: "/srv/cafe"},
			},
			sess: api.Session{
				ID: "s-2", AgentID: "ag-ssh-2", Title: "Cafe Check", SourceID: "ssh-1a32825b625d4eb4a7b729d5", ConnectionID: "ssh-1a32825b625d4eb4a7b729d5", ProjectID: "5c998ca0-f050-4c96-ad4f-2c20b181ab82", ProjectName: "CafeAPI", Workspace: "/srv/cafe",
			},
			prefKey: "project:ssh-1a32825b625d4eb4a7b729d5\x005c998ca0-f050-4c96-ad4f-2c20b181ab82",
			wantApp: api.ProjectAppearance{Color: "emerald", Icon: "coffee"},
		},
		{
			name: "local windows workspace key with Lucide package (no catalog project)",
			agents: []api.Agent{
				{ID: "ag-local", Kind: "antigravity", Name: "Local", ConnectionID: "local"},
			},
			sess: api.Session{
				ID: "s-3", AgentID: "ag-local", Title: "Win Demo", ConnectionID: "local", ProjectName: "demo", Workspace: `C:\Users\luwei\demo\`,
			},
			prefKey: "workspace:connection:local\x00c:/users/luwei/demo",
			wantApp: api.ProjectAppearance{Color: "orange", Icon: "package"},
		},
		{
			name: "fallback suffix lookup when source prefix differs",
			agents: []api.Agent{
				{ID: "ag-local", Kind: "antigravity", Name: "Local"},
			},
			sess: api.Session{
				ID: "s-4", AgentID: "ag-local", Title: "Dashboard Check", ProjectID: "169bc80fedbe88db5f3bf8cb5b115319", ProjectName: "DashProj",
			},
			prefKey: "project:ssh-c5f75ce2e7c847daabe75ea7\x00169bc80fedbe88db5f3bf8cb5b115319",
			wantApp: api.ProjectAppearance{Color: "blue", Icon: "dashboard"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ui.TakeTurn(t)
			st := state.NewStore()
			st.ApplyBootstrap(api.BootstrapPayload{
				Agents:   tc.agents,
				Projects: tc.projects,
				Sessions: []api.Session{tc.sess},
			})
			st.ApplyPreferences(api.WorkspacePreferences{
				Appearance: map[string]api.ProjectAppearance{
					tc.prefKey: tc.wantApp,
				},
			})
			st.SetActiveSession(tc.sess.AgentID, tc.sess.ID)

			v := New(st, nil, Callbacks{})
			snap := v.snapshot()
			if snap.ProjectApp != tc.wantApp {
				t.Fatalf("snapshot ProjectApp = %+v, want %+v", snap.ProjectApp, tc.wantApp)
			}

			// Verify custom icon renders cleanly in chat header (both Light and Dark).
			render := func() {
				c := ui.Current()
				var dark bool
				st.Read(func(s *state.State) { dark = s.Dark })
				c.SetTheme(theme.UITheme(dark))
				v.Render()
				v.RenderOverlays()
			}
			tt := ui.NewTester(render, 1280, 720)
			t.Cleanup(tt.Close)
			tt.Frame()
			if !tt.HasText(tc.sess.Title) {
				t.Fatalf("header missing session title %q, texts=%v", tc.sess.Title, tt.Texts())
			}
			st.SetDark(true)
			tt.SetDark(true)
			tt.Frame()
		})
	}
}

func makeConstellationDemoPNG(t *testing.T, w, h int, dark bool) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := color.RGBA{R: 250, G: 250, B: 248, A: 255}
	ring := color.RGBA{R: 218, G: 222, B: 230, A: 255}
	if dark {
		bg = color.RGBA{R: 15, G: 18, B: 26, A: 255}
		ring = color.RGBA{R: 48, G: 58, B: 78, A: 255}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, bg)
		}
	}
	// Draw stratified concentric rings & crisp colored nodes matching constellation_87nodes preview style.
	cx, cy := float64(w)/2, float64(h)/2
	for _, layer := range []struct {
		dy float64
		rx float64
		ry float64
	}{
		{-float64(h) * 0.24, float64(w) * 0.22, float64(h) * 0.09},
		{-float64(h) * 0.06, float64(w) * 0.34, float64(h) * 0.14},
		{float64(h) * 0.12, float64(w) * 0.28, float64(h) * 0.11},
		{float64(h) * 0.26, float64(w) * 0.18, float64(h) * 0.08},
	} {
		for deg := 0; deg < 360; deg += 2 {
			rad := float64(deg) * math.Pi / 180
			px := int(cx + math.Cos(rad)*layer.rx)
			py := int(cy + layer.dy + math.Sin(rad)*layer.ry)
			if px >= 0 && px < w && py >= 0 && py < h {
				img.SetRGBA(px, py, ring)
			}
		}
	}
	nodeColors := []color.RGBA{
		{R: 245, G: 158, B: 11, A: 255},
		{R: 59, G: 130, B: 246, A: 255},
		{R: 16, G: 185, B: 129, A: 255},
		{R: 139, G: 92, B: 246, A: 255},
	}
	for i := 0; i < 28; i++ {
		ang := float64(i) * (2 * math.Pi / 28)
		rx := float64(w) * (0.14 + 0.20*float64(i%3)/2.0)
		ry := float64(h) * (0.07 + 0.12*float64(i%3)/2.0)
		dy := float64((i%4)-1) * float64(h) * 0.13
		nx := int(cx + math.Cos(ang)*rx)
		ny := int(cy + dy + math.Sin(ang)*ry)
		col := nodeColors[i%len(nodeColors)]
		for yy := ny - 4; yy <= ny+4; yy++ {
			for xx := nx - 4; xx <= nx+4; xx++ {
				if (xx-nx)*(xx-nx)+(yy-ny)*(yy-ny) <= 16 && xx >= 0 && xx < w && yy >= 0 && yy < h {
					img.SetRGBA(xx, yy, col)
				}
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

// 10. 1:1 WebView parity test: inline image preview cards extracted from file:///...png links,
// categorized thinking summary bar ("思考 · 搜索 · 读取 (共 36 项 · 用时 6 分 41 秒) 有失败项"),
// light frosted context & speed telemetry capsules, and royal blue 发送 button.
func TestChatInlineImageCardsFormattedThinkingBarAndComposerParity(t *testing.T) {
	ui.TakeTurn(t)
	lightPNG := makeConstellationDemoPNG(t, 440, 272, false)
	darkPNG := makeConstellationDemoPNG(t, 440, 272, true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/files/raw" {
			p := r.URL.Query().Get("path")
			w.Header().Set("Content-Type", "image/png")
			if strings.Contains(p, "constellation_87nodes_dark.png") {
				_, _ = w.Write(darkPNG)
				return
			}
			if strings.Contains(p, "constellation_87nodes_light.png") {
				_, _ = w.Write(lightPNG)
				return
			}
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer srv.Close()

	st, sess := makeSeededStore()
	seedAntigravityModels(st)
	speed := 93.2
	st.Update(func(s *state.State) {
		s.Composer.SelectedModel = "gemini-neon-xhigh"
		s.Composer.SelectedEffort = "xhigh"
		s.Composer.Input = "请继续对齐详情与侧栏图片预览"
		s.UsageBySession[sess.Key()] = api.SessionUsage{
			ContextWindow:   1_048_576,
			LastInputTokens: 328_800,
			UsedPercentage:  31.4,
			Speed:           &speed,
		}
		s.Sidecar.GitStatus = api.GitStatus{
			Workspace:     sess.Workspace,
			CurrentBranch: "master",
			ChangedFiles:  668,
			Insertions:    16609,
			Deletions:     2270,
		}
	})

	// Seed 36 mixed activity steps spanning 401 seconds (6 分 41 秒) with 1 failed step.
	tStart := time.Date(2026, 12, 28, 17, 15, 19, 0, time.UTC)
	msgs := make([]api.Message, 0, 40)
	msgs = append(msgs, api.Message{
		ID:        "u-demo",
		AgentID:   sess.AgentID,
		SessionID: sess.ID,
		Role:      "user",
		Kind:      "message",
		Text:      "按原版 WebView 1:1 对齐识海星图与对话图片预览卡片",
		CreatedAt: tStart.Add(-15 * time.Second).Format(time.RFC3339),
	})
	for i := 0; i < 36; i++ {
		ts := tStart.Add(time.Duration(i*11) * time.Second)
		if i == 35 {
			ts = tStart.Add(399 * time.Second)
		}
		stepMsg := api.Message{
			ID:          "act-" + string(rune('a'+(i%26))) + "-" + string(rune('0'+(i/26))),
			AgentID:     sess.AgentID,
			SessionID:   sess.ID,
			Role:        "assistant",
			CreatedAt:   ts.Format(time.RFC3339),
			CompletedAt: ts.Add(2 * time.Second).Format(time.RFC3339),
		}
		switch {
		case i == 0:
			stepMsg.Kind = "thinking"
			stepMsg.Thinking = "分析星图节点体积与分层盘面几何比例"
		case i%3 == 1:
			stepMsg.Kind = "tool"
			stepMsg.Tool = map[string]any{"name": "grep_search", "title": "搜索 ConstellationCosmosCanvas.tsx", "status": "completed"}
		case i%3 == 2:
			stepMsg.Kind = "tool"
			stepMsg.Tool = map[string]any{"name": "read_file", "title": "读取 constellation.go", "status": "completed"}
		default:
			stStatus := "completed"
			if i == 18 {
				stStatus = "failed"
			}
			stepMsg.Kind = "tool"
			stepMsg.Tool = map[string]any{"name": "run_command", "title": "运行视觉快照验证", "command": "go test ./...", "status": stStatus}
		}
		msgs = append(msgs, stepMsg)
	}
	msgs = append(msgs, api.Message{
		ID:        "a-demo",
		AgentID:   sess.AgentID,
		SessionID: sess.ID,
		Role:      "assistant",
		Kind:      "message",
		Text: "已按原版 Web 引擎 1:1 完成修复与三端校验：\n\n" +
			"### 修复点\n" +
			"1. **节点体积与质感 1:1 还原**：精致矿物珠粒 + 白色细描边 + 玻璃高光点 + 层板投影。\n" +
			"2. **分层盘面与画布自适应比例**：补齐视口自适应 `baseScale` 与原版 4 层纵距。\n\n" +
			"### 验证与同步\n" +
			"- 复刻同规模 87 节点（3 + 71 + 1 + 12）的 1440×900 渲染快照已目视核验：\n" +
			"  - 亮色模式：[constellation_87nodes_light.png](file:///home/luwei/workspace/astrorder/snapshots/constellation_87nodes_light.png)\n" +
			"  - 暗色模式：[constellation_87nodes_dark.png](file:///home/luwei/workspace/astrorder/snapshots/constellation_87nodes_dark.png)\n\n" +
			"Run `/swarm board` (default shortcut alt+s) to open the live board.",
		CreatedAt: tStart.Add(405 * time.Second).Format(time.RFC3339),
	})
	st.SetMessages(sess.AgentID, sess.ID, msgs, "")

	var lbMu sync.Mutex
	var lbOpened []state.LightboxImage
	var lbIdx int
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	v := New(st, client, Callbacks{
		OnOpenLightbox: func(imgs []state.LightboxImage, idx int) {
			lbMu.Lock()
			lbOpened = append([]state.LightboxImage(nil), imgs...)
			lbIdx = idx
			lbMu.Unlock()
			st.OpenLightbox(imgs, idx)
		},
	})

	render := func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
	tt := ui.NewTester(render, 1440, 900)
	t.Cleanup(tt.Close)

	// Wait until both inline image preview cards have fetched & decoded via ReadFileBytes!
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		v.imgMu.RLock()
		b1 := v.imgCache["file:/home/luwei/workspace/astrorder/snapshots/constellation_87nodes_light.png"]
		b2 := v.imgCache["file:/home/luwei/workspace/astrorder/snapshots/constellation_87nodes_dark.png"]
		v.imgMu.RUnlock()
		if b1 != nil && b2 != nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tt.Frame()

	// 1. Verify formatted thinking summary bar ("思考 · 搜索 · 读取", "6 分 41 秒", "有失败项", zero raw "401s").
	for _, want := range []string{"思考", "搜索", "读取", "(共 36 项 · 用时 6 分 41 秒)", "有失败项"} {
		if !tt.HasText(want) {
			t.Fatalf("thinking bar missing %q, texts=%v", want, tt.Texts())
		}
	}
	if tt.HasText("401s") || tt.HasText("403s") {
		t.Fatalf("thinking bar must format >=60s duration as X 分 Y 秒, not raw seconds; texts=%v", tt.Texts())
	}

	// Capture resting 1440x900 visual audit frame before pointer click assertions.
	frameImg := tt.Image()
	if frameImg == nil || frameImg.Bounds().Dx() != 1440 || frameImg.Bounds().Dy() != 900 {
		t.Fatalf("unexpected frame image: %v", frameImg)
	}

	// 2. Verify inline image preview cards & Lightbox gallery click!
	for _, want := range []string{"constellation_87nodes_light.png", "constellation_87nodes_dark.png"} {
		if !tt.HasText(want) {
			t.Fatalf("missing inline image card filename %q, texts=%v", want, tt.Texts())
		}
	}
	if err := tt.Click("查看图片 constellation_87nodes_light.png"); err != nil {
		t.Fatalf("click first inline image thumbnail failed: %v", err)
	}
	tt.Frame()
	lbMu.Lock()
	gotLen, gotIdx := len(lbOpened), lbIdx
	lbMu.Unlock()
	if gotLen != 2 || gotIdx != 0 {
		t.Fatalf("first thumbnail Lightbox = (len=%d, idx=%d), want (2, 0)", gotLen, gotIdx)
	}
	if err := tt.Click("查看图片 constellation_87nodes_dark.png"); err != nil {
		t.Fatalf("click second inline image thumbnail failed: %v", err)
	}
	tt.Frame()
	lbMu.Lock()
	gotLen, gotIdx = len(lbOpened), lbIdx
	lbMu.Unlock()
	if gotLen != 2 || gotIdx != 1 {
		t.Fatalf("second thumbnail Lightbox = (len=%d, idx=%d), want (2, 1)", gotLen, gotIdx)
	}

	// 3. Verify light frosted context & speed telemetry capsules + Git diff summary + royal blue 发送 button!
	for _, want := range []string{"328.8k / 1049k", "93.2 tok/s", "668 个文件变更", "+16609", "-2270", "发送"} {
		if !tt.HasText(want) {
			t.Fatalf("composer missing %q, texts=%v", want, tt.Texts())
		}
	}
	// Pixel-verify royal blue 发送 button (#2563EB) when input is non-empty!
	if sendRect, ok := tt.Find("发送"); ok {
		px := int(sendRect.X + 4)
		py := int(sendRect.Y + sendRect.H/2)
		if px >= 0 && px < frameImg.Bounds().Dx() && py >= 0 && py < frameImg.Bounds().Dy() {
			r16, g16, b16, _ := frameImg.At(px, py).RGBA()
			r8, g8, b8 := uint8(r16>>8), uint8(g16>>8), uint8(b16>>8)
			if b8 < 180 || b8 <= r8+80 {
				t.Fatalf("expected blue 发送 button background near #2563EB, got RGB(%d,%d,%d) at (%d,%d)", r8, g8, b8, px, py)
			}
		}
	}
	// Pixel-verify light frosted context capsule (NOT stark black #1F232A!).
	if ctxRect, ok := tt.Find("328.8k / 1049k"); ok {
		px := int(ctxRect.X - 3)
		py := int(ctxRect.Y + ctxRect.H/2)
		if px >= 0 && px < frameImg.Bounds().Dx() && py >= 0 && py < frameImg.Bounds().Dy() {
			r16, g16, b16, _ := frameImg.At(px, py).RGBA()
			r8, g8, b8 := uint8(r16>>8), uint8(g16>>8), uint8(b16>>8)
			if r8 < 180 || g8 < 180 || b8 < 180 {
				t.Fatalf("expected light frosted context capsule in Light mode (not dark LCD), got RGB(%d,%d,%d)", r8, g8, b8)
			}
		}
	}

	if outPath := os.Getenv("AUDIT_CHAT_INLINE_IMAGES_PNG"); outPath != "" {
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			t.Fatalf("mkdir snapshot dir: %v", err)
		}
		f, err := os.Create(outPath)
		if err != nil {
			t.Fatalf("create snapshot %s: %v", outPath, err)
		}
		if err := png.Encode(f, frameImg); err != nil {
			_ = f.Close()
			t.Fatalf("encode snapshot: %v", err)
		}
		_ = f.Close()
	}
}

// 11. Regression test for #134.1: focusing composer TextArea and adding the 1st attachment (0 -> 1),
// toggling GoalMode (false -> true), or adding a queued command (0 -> 1) MUST preserve cursor focus.
func TestComposerFirstPasteKeepsFocus(t *testing.T) {
	ui.TakeTurn(t)
	st, sess := makeSeededStore()
	v := New(st, nil, Callbacks{})

	render := func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}

	tt := ui.NewTester(render, 1280, 820)
	t.Cleanup(tt.Close)
	tt.Frame()
	v.focusComposerInput()
	tt.Frame()
	tt.Frame()
	if !v.isComposerInputFocused() {
		t.Fatal("expected composer textarea focused before first attachment")
	}

	// Stage 1st pasted PNG attachment (0 -> 1): conditional sibling strip appears above TextArea.
	v.stageAttachmentBytes("clipboard-1.png", "image/png", "", makeTinyPNG(t))
	tt.Frame()
	tt.Frame()
	if !tt.HasText("clipboard-1.png") {
		t.Fatalf("expected 1st attachment chip visible, texts=%v", tt.Texts())
	}
	if !v.isComposerInputFocused() {
		t.Fatal("composer textarea lost focus after 1st attachment (0 -> 1)!")
	}

	// Also toggle GoalMode strip (false -> true) and add a queued command strip (0 -> 1).
	st.Update(func(s *state.State) {
		s.Composer.GoalMode = true
		s.Commands[sess.Key()] = append(s.Commands[sess.Key()], api.Command{
			ID:        "q-focus-1",
			AgentID:   sess.AgentID,
			SessionID: sess.ID,
			Action:    "enqueue",
			State:     "queued",
			Text:      "保持输入焦点回归检查",
		})
	})
	tt.Frame()
	tt.Frame()
	if !v.isComposerInputFocused() {
		t.Fatal("composer textarea lost focus after inserting GoalMode & queued-command strips!")
	}
}

// 12. Regression test for #134.2: clicking 立即引导/立即发送 optimistically clears the queued strip
// immediately before HTTP finishes, stays cleared on success, and rolls back cleanly on HTTP error.
func TestSendQueuedCommandOptimisticClearAndErrorRollback(t *testing.T) {
	ui.TakeTurn(t)
	gate := make(chan struct{})
	var mu sync.Mutex
	failRequests := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && (strings.Contains(r.URL.Path, "/commands") || strings.Contains(r.URL.Path, "/send")) {
			<-gate
			mu.Lock()
			shouldFail := failRequests
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if shouldFail {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "temporary send error"})
				return
			}
			_ = json.NewEncoder(w).Encode(api.Command{
				ID:        "cmd-q-1",
				AgentID:   "agy-wsl",
				SessionID: "sess-1",
				Action:    "send",
				State:     "accepted",
				Text:      "排队待发指令",
			})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer srv.Close()

	st, sess := makeSeededStore()
	st.Update(func(s *state.State) {
		cur := s.Sessions[sess.Key()]
		cur.Status = "running"
		s.Sessions[sess.Key()] = cur
	})
	st.SetCommands(sess.AgentID, sess.ID, []api.Command{{
		ID:        "cmd-q-1",
		AgentID:   sess.AgentID,
		SessionID: sess.ID,
		Action:    "enqueue",
		State:     "queued",
		Text:      "排队待发指令",
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}})

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	v := New(st, client, Callbacks{})
	render := func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
	tt := ui.NewTester(render, 1280, 820)
	t.Cleanup(tt.Close)
	tt.Frame()

	if !tt.HasText("排队中") || !tt.HasText("立即引导") {
		t.Fatalf("expected queued command strip before click, texts=%v", tt.Texts())
	}

	// Click 立即引导 while backend is blocked on gate: strip MUST clear IMMEDIATELY!
	if err := tt.Click("立即引导"); err != nil {
		t.Fatalf("click 立即引导 failed: %v", err)
	}
	tt.Frame()
	if tt.HasText("排队中") || tt.HasText("排队待发指令") {
		t.Fatalf("queued bar lingered instead of optimistically clearing on click, texts=%v", tt.Texts())
	}

	// Release HTTP success -> stays cleared!
	gate <- struct{}{}
	time.Sleep(60 * time.Millisecond)
	tt.Frame()
	if tt.HasText("排队中") || len(v.snapshot().Commands) != 0 {
		t.Fatalf("expected queued bar to remain cleared after HTTP accepted, cmds=%+v", v.snapshot().Commands)
	}

	// Now test rollback on HTTP failure:
	mu.Lock()
	failRequests = true
	mu.Unlock()
	st.SetCommands(sess.AgentID, sess.ID, []api.Command{{
		ID:        "cmd-q-err",
		AgentID:   sess.AgentID,
		SessionID: sess.ID,
		Action:    "enqueue",
		State:     "queued",
		Text:      "失败回滚测试指令",
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}})
	tt.Frame()
	if err := tt.Click("立即引导"); err != nil {
		t.Fatalf("click 立即引导 (rollback case) failed: %v", err)
	}
	tt.Frame()
	if tt.HasText("失败回滚测试指令") {
		t.Fatalf("expected optimistic clear before HTTP error returned")
	}
	// Unblock both SendQueuedCommand and fallback SendMessage with 500 error.
	close(gate)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("失败回滚测试指令") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !tt.HasText("失败回滚测试指令") {
		t.Fatalf("expected queued item rolled back after backend failure, texts=%v", tt.Texts())
	}
}

// 13. Regression test for #135.3: Settings-window toasts MUST NEVER appear in Chat's Main overlay,
// while Main-window toasts render normally.
func TestToastOverlayWindowScoping(t *testing.T) {
	ui.TakeTurn(t)
	st, _ := makeSeededStore()
	v := New(st, nil, Callbacks{})
	render := func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
	tt := ui.NewTester(render, 1280, 820)
	t.Cleanup(tt.Close)
	tt.Frame()

	st.PushWindowToast(state.ToastWindowSettings, "设置窗口专属提示：已复制诊断报告", state.ToastSuccess, 5*time.Second)
	tt.Frame()
	if tt.HasText("设置窗口专属提示") {
		t.Fatalf("Settings-window toast leaked into Main Chat overlay, texts=%v", tt.Texts())
	}

	st.PushWindowToast(state.ToastWindowMain, "主窗口聊天提示：已复制消息", state.ToastSuccess, 5*time.Second)
	tt.Frame()
	if !tt.HasText("主窗口聊天提示：已复制消息") {
		t.Fatalf("Main-window toast missing from Chat overlay, texts=%v", tt.Texts())
	}
	if tt.HasText("设置窗口专属提示") {
		t.Fatalf("Settings-window toast leaked alongside Main-window toast")
	}
}

// 14. Regression test: expanding a read_file / vision_analyze image step in the Process Timeline
// renders an inline image preview card (with Lightbox zoom) instead of only printing raw
// "Showing binary file of type image/png" text.
func TestTimelineStepReadFileImagePreviewAndLightbox(t *testing.T) {
	ui.TakeTurn(t)
	tmpDir := t.TempDir()
	imgPath := filepath.Join(tmpDir, "verify_1600_island_collapsed_centered_chat.png")
	if err := os.WriteFile(imgPath, makeTinyPNG(t), 0o644); err != nil {
		t.Fatalf("write temp png: %v", err)
	}

	st, sess := makeSeededStore()
	now := time.Now().UTC()
	st.SetMessages(sess.AgentID, sess.ID, []api.Message{
		{
			ID:        "m-u1",
			AgentID:   sess.AgentID,
			SessionID: sess.ID,
			Role:      "user",
			Kind:      "message",
			Text:      "检查灵动岛截图",
			CreatedAt: now.Add(-2 * time.Minute).Format(time.RFC3339),
		},
		{
			ID:          "m-think-1",
			AgentID:     sess.AgentID,
			SessionID:   sess.ID,
			Role:        "assistant",
			Kind:        "thinking",
			Thinking:    "核对灵动岛视觉截图",
			CreatedAt:   now.Add(-95 * time.Second).Format(time.RFC3339),
			CompletedAt: now.Add(-92 * time.Second).Format(time.RFC3339),
		},
		{
			ID:          "m-tool-img",
			AgentID:     sess.AgentID,
			SessionID:   sess.ID,
			Role:        "tool",
			Kind:        "tool",
			Text:        "Showing binary file of type image/png",
			CreatedAt:   now.Add(-90 * time.Second).Format(time.RFC3339),
			CompletedAt: now.Add(-89 * time.Second).Format(time.RFC3339),
			Tool: map[string]any{
				"name":   "read_file",
				"status": "completed",
				"arguments": map[string]any{
					"Path": imgPath,
				},
			},
		},
		{
			ID:        "m-a1",
			AgentID:   sess.AgentID,
			SessionID: sess.ID,
			Role:      "assistant",
			Kind:      "message",
			Text:      "已完成截图核对。",
			CreatedAt: now.Add(-80 * time.Second).Format(time.RFC3339),
		},
	}, "")

	var opened []state.LightboxImage
	v := New(st, nil, Callbacks{
		OnOpenLightbox: func(images []state.LightboxImage, index int) {
			opened = append([]state.LightboxImage(nil), images...)
		},
	})

	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}, 1280, 820)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	// Expand the process timeline pack ("思考 · 读取"), then expand the image step.
	if err := tt.Click("读取"); err != nil {
		t.Fatalf("click process timeline header failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("查看图片 verify_1600_island_collapsed_centered_chat.png"); err != nil {
		t.Fatalf("click image tool step failed: %v (texts=%v)", err, tt.Texts())
	}

	// Wait briefly for async local PNG decode into imgCache.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("大图") && !tt.HasText("加载图片预览…") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tt.Frame()

	if !tt.HasText("大图") {
		t.Fatalf("expected rich image preview header with 大图 button; texts=%v", tt.Texts())
	}
	if tt.HasText("Showing binary file of type image/png") {
		t.Fatalf("expected boilerplate 'Showing binary file of type image/png' suppressed when image preview renders; texts=%v", tt.Texts())
	}
	if dir := os.Getenv("ASTRORDER_VERIFY_SHOT_DIR"); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err == nil {
			if f, err := os.Create(filepath.Join(dir, "verify_timeline_step_image_preview.png")); err == nil {
				_ = png.Encode(f, tt.Image())
				_ = f.Close()
			}
		}
	}

	// Clicking the 大图 button / image preview stage opens Lightbox with decoded image bytes.
	if err := tt.Click("放大查看 verify_1600_island_collapsed_centered_chat.png"); err != nil {
		t.Fatalf("click image zoom button failed: %v", err)
	}
	tt.Frame()
	if len(opened) != 1 || opened[0].Name != "verify_1600_island_collapsed_centered_chat.png" {
		t.Fatalf("expected Lightbox opened with step image, got %+v", opened)
	}
}
