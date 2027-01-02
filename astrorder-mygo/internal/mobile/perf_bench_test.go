package mobile

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

func makeHeavyMobileApp(sessionCount, msgCount int) (*MobileApp, *state.Store) {
	st := state.NewStore()
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)

	const numProjects = 20
	projects := make([]api.Project, 0, numProjects)
	for p := 0; p < numProjects; p++ {
		pid := fmt.Sprintf("proj-%02d", p)
		projects = append(projects, api.Project{
			ID:          pid,
			ProjectID:   pid,
			ProjectName: fmt.Sprintf("workspace-%02d", p),
			Workspace:   fmt.Sprintf("/home/luwei/workspace/proj-%02d", p),
			UpdatedAt:   now.Add(-time.Duration(p*15) * time.Minute).Format(time.RFC3339),
		})
	}

	sessions := make([]api.Session, 0, sessionCount)
	for i := 0; i < sessionCount; i++ {
		p := i % numProjects
		pid := fmt.Sprintf("proj-%02d", p)
		status := "idle"
		if i == 0 || i == 3 {
			status = "running"
		}
		sessions = append(sessions, api.Session{
			ID:          fmt.Sprintf("sess-%04d", i),
			AgentID:     "agy-local",
			Title:       fmt.Sprintf("工程优化任务 #%d — 排查 Metal 渲染与滚动流畅度", i),
			Workspace:   fmt.Sprintf("/home/luwei/workspace/proj-%02d", p),
			Status:      status,
			ProjectID:   pid,
			ProjectName: fmt.Sprintf("workspace-%02d", p),
			UpdatedAt:   now.Add(-time.Duration(i*3) * time.Minute).Format(time.RFC3339),
		})
	}

	st.ApplyBootstrap(api.BootstrapPayload{
		Agents: []api.Agent{
			{ID: "agy-local", Kind: "antigravity", Name: "Antigravity"},
			{ID: "codex-wsl", Kind: "codex", Name: "Codex"},
		},
		Projects: projects,
		Sessions: sessions,
	})
	st.SetActiveSession("agy-local", "sess-0000")

	// Expand 4 projects so the drawer list has plenty of scrollable rows.
	st.Update(func(s *state.State) {
		s.Connected = true
		if s.Sidebar.CollapsedProjects == nil {
			s.Sidebar.CollapsedProjects = make(map[string]bool)
		}
		for p := 0; p < 4; p++ {
			s.Sidebar.CollapsedProjects[fmt.Sprintf("proj-%02d", p)] = false
		}
		if s.SessionPins == nil {
			s.SessionPins = make(map[string]bool)
		}
		for i := 0; i < 6; i++ {
			s.SessionPins[api.ScopeKey("agy-local", fmt.Sprintf("sess-%04d", i))] = true
		}
	})

	msgs := make([]api.Message, 0, msgCount*3)
	for i := 0; i < msgCount; i++ {
		msgs = append(msgs,
			api.Message{
				ID:        fmt.Sprintf("u-%03d", i),
				SessionID: "sess-0000",
				AgentID:   "agy-local",
				Role:      "user",
				Kind:      "message",
				Text:      fmt.Sprintf("第 %d 轮：请分析当前 iOS 原生滑动掉帧与内存占用情况，并给出具体修复代码。", i+1),
				CreatedAt: now.Add(-time.Duration((msgCount-i)*2) * time.Minute).Format(time.RFC3339),
			},
			api.Message{
				ID:          fmt.Sprintf("tl-%03d", i),
				SessionID:   "sess-0000",
				AgentID:     "agy-local",
				Role:        "tool",
				Kind:        "tool",
				Tool:        map[string]any{"name": "run_command", "title": "分析性能火焰图", "command": "go test -bench=.", "status": "completed"},
				CreatedAt:   now.Add(-time.Duration((msgCount-i)*2)*time.Minute + 5*time.Second).Format(time.RFC3339),
				CompletedAt: now.Add(-time.Duration((msgCount-i)*2)*time.Minute + 8*time.Second).Format(time.RFC3339),
			},
			api.Message{
				ID:        fmt.Sprintf("a-%03d", i),
				SessionID: "sess-0000",
				AgentID:   "agy-local",
				Role:      "assistant",
				Kind:      "message",
				Model:     "gemini-neon-xhigh",
				Text:      fmt.Sprintf("### 第 %d 轮分析结论\n\n已完成 **iPhone 15 Pro (120Hz ProMotion)** 滚动链路审计：\n\n- 缓存 `captureSnapshot` 与 `buildMobileStreamRows`，消除每帧 O(N) 拷贝\n- 预计算抽屉分组与相对时间文本，避免滚动时执行 `time.Parse`\n\n```go\nfunc fastScrollFrame(ver uint64) bool {\n    return ver == cachedVer\n}\n```\n\n%s", i+1, strings.Repeat("保持 8.33ms 帧预算内完成构建、排版与提交。", 3)),
				CreatedAt: now.Add(-time.Duration((msgCount-i)*2)*time.Minute + 12*time.Second).Format(time.RFC3339),
			},
		)
	}
	st.SetMessages("agy-local", "sess-0000", msgs, "cursor-older-page")
	st.SetSessionModels(sampleMobileModels(), &api.SessionModelBinding{
		Provider: "antigravity",
		Model:    "gemini-neon-xhigh",
		Effort:   "xhigh",
	})

	app := NewMobileApp(st, nil, ServerConfig{ActiveURL: "http://127.0.0.1:30001"})
	return app, st
}

func BenchmarkMobileDrawerScroll559Sessions(b *testing.B) {
	ui.TakeTurn(b)
	app, _ := makeHeavyMobileApp(559, 40)
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	tt := ui.NewTesterWith(app.View, 390, 844, ui.TesterOptions{
		Now:         now,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	b.Cleanup(tt.Close)
	tt.SetInsets(59, 0, 34, 0)
	app.SetInvalidate(func() {})
	app.OpenDrawer()
	tt.Frame()
	tt.Frame()

	// Simulate active vertical scroll frames inside the 559-session drawer.
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%20 == 0 {
			tt.FingerDown(ui.Point{X: 160, Y: 620})
		}
		y := float32(620 - (i%20)*18)
		tt.FingerMove(ui.Point{X: 160, Y: y})
		tt.Advance(8333 * time.Microsecond) // 120Hz frame step
		tt.Frame()
		if i%20 == 19 {
			tt.FingerUp(ui.Point{X: 160, Y: y})
			tt.Frame()
		}
	}
}

func BenchmarkMobileChatScroll60MarkdownTurns(b *testing.B) {
	ui.TakeTurn(b)
	app, _ := makeHeavyMobileApp(100, 60)
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	tt := ui.NewTesterWith(app.View, 390, 844, ui.TesterOptions{
		Now:         now,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	b.Cleanup(tt.Close)
	tt.SetInsets(59, 0, 34, 0)
	app.SetInvalidate(func() {})
	tt.Frame()
	tt.Frame()

	// Simulate active vertical scroll frames across rich Markdown + Code + Timeline chat stream.
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%20 == 0 {
			tt.FingerDown(ui.Point{X: 195, Y: 320})
		}
		y := float32(320 + (i%20)*18)
		tt.FingerMove(ui.Point{X: 195, Y: y})
		tt.Advance(8333 * time.Microsecond) // 120Hz frame step
		tt.Frame()
		if i%20 == 19 {
			tt.FingerUp(ui.Point{X: 195, Y: y})
			tt.Frame()
		}
	}
}

func TestMobileScrollFrameCostDiagnostics(t *testing.T) {
	ui.TakeTurn(t)
	measure := func(name string, openDrawer bool, startX, startY, stepY float32) {
		app, _ := makeHeavyMobileApp(559, 60)
		viewCalls := 0
		wrapped := func() {
			viewCalls++
			app.View()
		}
		now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
		tt := ui.NewTesterWith(wrapped, 390, 844, ui.TesterOptions{
			Now:         now,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		defer tt.Close()
		tt.SetInsets(59, 0, 34, 0)
		app.SetInvalidate(func() {})
		if openDrawer {
			app.OpenDrawer()
		}
		tt.Frame()
		tt.Frame()

		const steps = 40
		viewCalls = 0
		t0 := time.Now()
		tt.FingerDown(ui.Point{X: startX, Y: startY})
		tt.Frame()
		for i := 1; i <= steps; i++ {
			tt.FingerMove(ui.Point{X: startX, Y: startY + float32(i)*stepY})
			tt.Frame()
		}
		tt.FingerUp(ui.Point{X: startX, Y: startY + float32(steps)*stepY})
		tt.Frame()
		elapsed := time.Since(t0)

		t.Logf("[%s] %d scroll steps -> total=%v, avg=%.2f ms/step, viewCalls=%d (%.2f View()/step)",
			name, steps, elapsed, float64(elapsed.Microseconds())/1000.0/float64(steps),
			viewCalls, float64(viewCalls)/float64(steps))
	}

	measure("Drawer-559-Sessions", true, 160, 660, -10)
	measure("Chat-60-MarkdownTurns", false, 195, 260, +10)
}

func TestMobileScrollCachesStayStableAcrossFrames(t *testing.T) {
	ui.TakeTurn(t)
	app, _ := makeHeavyMobileApp(559, 60)
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	tt := ui.NewTesterWith(app.View, 390, 844, ui.TesterOptions{
		Now:         now,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	t.Cleanup(tt.Close)
	tt.SetInsets(59, 0, 34, 0)
	app.SetInvalidate(func() {})
	tt.Frame()
	tt.Frame()

	// 1. Chat scroll must reuse the exact same cachedStreamRows backing array across scroll frames.
	if len(app.cachedStreamRows) == 0 {
		t.Fatalf("expected cachedStreamRows populated after initial chat frame")
	}
	streamPtrBefore := &app.cachedStreamRows[0]
	tt.FingerDown(ui.Point{X: 195, Y: 300})
	tt.Frame()
	for y := float32(315); y <= 480; y += 15 {
		tt.FingerMove(ui.Point{X: 195, Y: y})
		tt.Frame()
	}
	tt.FingerUp(ui.Point{X: 195, Y: 480})
	tt.Frame()
	if &app.cachedStreamRows[0] != streamPtrBefore {
		t.Fatalf("cachedStreamRows was rebuilt unnecessarily during chat scroll")
	}

	// 2. Drawer scroll with 559 sessions must reuse the exact same cachedDrawerRows backing array.
	app.OpenDrawer()
	tt.Frame()
	tt.Frame()
	if len(app.cachedDrawerRows) == 0 {
		t.Fatalf("expected cachedDrawerRows populated after opening drawer")
	}
	drawerPtrBefore := &app.cachedDrawerRows[0]
	tt.FingerDown(ui.Point{X: 160, Y: 640})
	tt.Frame()
	for y := float32(620); y >= 320; y -= 20 {
		tt.FingerMove(ui.Point{X: 160, Y: y})
		tt.Frame()
	}
	tt.FingerUp(ui.Point{X: 160, Y: 320})
	tt.Frame()
	if &app.cachedDrawerRows[0] != drawerPtrBefore {
		t.Fatalf("cachedDrawerRows was rebuilt unnecessarily during 559-session drawer scroll")
	}
}
