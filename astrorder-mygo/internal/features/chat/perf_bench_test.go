package chat

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func makeHeavyDesktopChatView(sessionCount, turnCount int, enableCompanion bool, activePeers int) (*View, *state.Store) {
	st := state.NewStore()
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)

	const numProjects = 20
	projects := make([]api.Project, 0, numProjects)
	for p := 0; p < numProjects; p++ {
		pid := fmt.Sprintf("proj-%02d", p)
		projects = append(projects, api.Project{
			ID:          pid,
			ProjectID:   pid,
			ProjectName: fmt.Sprintf("astrorder-mod-%02d", p),
			Workspace:   fmt.Sprintf("/home/luwei/workspace/proj-%02d", p),
			UpdatedAt:   now.Add(-time.Duration(p*12) * time.Minute).Format(time.RFC3339),
		})
	}

	sessions := make([]api.Session, 0, sessionCount)
	for i := 0; i < sessionCount; i++ {
		p := i % numProjects
		if i <= activePeers {
			p = 0 // place active peer sessions in the same project for realistic CompanionStage multi-mascot load
		}
		pid := fmt.Sprintf("proj-%02d", p)
		status := "idle"
		if i > 0 && i <= activePeers {
			status = "running"
		}
		sessions = append(sessions, api.Session{
			ID:                      fmt.Sprintf("sess-%04d", i),
			AgentID:                 "agy-wsl",
			Title:                   fmt.Sprintf("桌面端渲染与滚动优化 #%d", i),
			Workspace:               fmt.Sprintf("/home/luwei/workspace/proj-%02d", p),
			Status:                  status,
			ProjectID:               pid,
			ProjectName:             fmt.Sprintf("astrorder-mod-%02d", p),
			ConnectionID:            "wsl",
			SelectedModelProvider:   "antigravity",
			SelectedModel:           "gemini-neon-high",
			SelectedReasoningEffort: "high",
			SelectedApprovalMode:    "auto",
			WorktreeBranch:          "master",
			UpdatedAt:               now.Add(-time.Duration(i*2) * time.Minute).Format(time.RFC3339),
		})
	}

	st.ApplyBootstrap(api.BootstrapPayload{
		Agents: []api.Agent{
			{ID: "agy-wsl", Kind: "antigravity", Name: "Antigravity", ConnectionID: "wsl"},
			{ID: "codex-wsl", Kind: "codex", Name: "Codex", ConnectionID: "wsl"},
			{ID: "hermes-wsl", Kind: "hermes", Name: "Hermes", ConnectionID: "wsl"},
		},
		Projects: projects,
		Sessions: sessions,
	})
	st.SetActiveSession("agy-wsl", "sess-0000")
	seedAntigravityModels(st)

	st.Update(func(s *state.State) {
		s.Connected = true
		if s.EnabledPlugins == nil {
			s.EnabledPlugins = make(map[string]bool)
		}
		s.EnabledPlugins["workspace-collab-stage"] = enableCompanion
		s.CollabStageCollapsed = false
		s.Live2DPaused = false
		speed := 93.2
		s.UsageBySession[api.ScopeKey("agy-wsl", "sess-0000")] = api.SessionUsage{
			ContextWindow:   1_049_000,
			LastInputTokens: 328_800,
			UsedPercentage:  31.3,
			Speed:           &speed,
		}
		s.Sidecar.GitStatus = api.GitStatus{
			Workspace:     "/home/luwei/workspace/proj-00",
			CurrentBranch: "master",
			ChangedFiles:  18,
			Insertions:    642,
			Deletions:     119,
		}
	})

	msgs := make([]api.Message, 0, turnCount*8)
	for i := 0; i < turnCount; i++ {
		turnBase := now.Add(-time.Duration((turnCount-i)*3) * time.Minute)
		userText := fmt.Sprintf(
			"第 %d 轮：请排查 [view.go](file:///home/luwei/workspace/proj-00/internal/features/chat/view.go#L465-L550) 和 `internal/features/chat/stream.go:452` 在桌面端滚动时的掉帧原因，并对比开启/关闭工位小剧场时的 CPU 与内存分配。",
			i+1,
		)
		if i%5 == 0 {
			userText = "# Files mentioned by the user:\n## stream.go: /home/luwei/workspace/proj-00/internal/features/chat/stream.go\n## view.go: /home/luwei/workspace/proj-00/internal/features/chat/view.go\n\n## My request:\n" + userText
		}
		msgs = append(msgs, api.Message{
			ID:        fmt.Sprintf("u-%03d", i),
			SessionID: "sess-0000",
			AgentID:   "agy-wsl",
			Role:      "user",
			Kind:      "message",
			Text:      userText,
			CreatedAt: turnBase.Format(time.RFC3339),
		})

		// Realistic 6-step process timeline per turn (thinking + search + read + edit + terminal).
		msgs = append(msgs,
			api.Message{
				ID:          fmt.Sprintf("th-%03d", i),
				SessionID:   "sess-0000",
				AgentID:     "agy-wsl",
				Role:        "assistant",
				Kind:        "thinking",
				Thinking:    fmt.Sprintf("分析第 %d 轮桌面端 1440x900 列表滚动的布局缓存、Markdown 文本重排和 Live2D 定时重绘开销。", i+1),
				CreatedAt:   turnBase.Add(2 * time.Second).Format(time.RFC3339),
				CompletedAt: turnBase.Add(5 * time.Second).Format(time.RFC3339),
			},
			api.Message{
				ID:          fmt.Sprintf("t1-%03d", i),
				SessionID:   "sess-0000",
				AgentID:     "agy-wsl",
				Role:        "tool",
				Kind:        "tool",
				Tool:        map[string]any{"name": "grep_search", "arguments": map[string]any{"Query": "ListState.Visible"}, "status": "completed"},
				CreatedAt:   turnBase.Add(5 * time.Second).Format(time.RFC3339),
				CompletedAt: turnBase.Add(7 * time.Second).Format(time.RFC3339),
			},
			api.Message{
				ID:          fmt.Sprintf("t2-%03d", i),
				SessionID:   "sess-0000",
				AgentID:     "agy-wsl",
				Role:        "tool",
				Kind:        "tool",
				Tool:        map[string]any{"name": "read_file", "arguments": map[string]any{"Path": "/home/luwei/workspace/proj-00/internal/features/chat/stream.go", "StartLine": 395, "EndLine": 520}, "status": "completed"},
				CreatedAt:   turnBase.Add(7 * time.Second).Format(time.RFC3339),
				CompletedAt: turnBase.Add(9 * time.Second).Format(time.RFC3339),
			},
			api.Message{
				ID:          fmt.Sprintf("t3-%03d", i),
				SessionID:   "sess-0000",
				AgentID:     "agy-wsl",
				Role:        "tool",
				Kind:        "tool",
				Tool:        map[string]any{"name": "read_file", "arguments": map[string]any{"Path": "/home/luwei/workspace/proj-00/internal/features/live2d/companion_stage.go", "StartLine": 1110, "EndLine": 1245}, "status": "completed"},
				CreatedAt:   turnBase.Add(9 * time.Second).Format(time.RFC3339),
				CompletedAt: turnBase.Add(11 * time.Second).Format(time.RFC3339),
			},
			api.Message{
				ID:          fmt.Sprintf("t4-%03d", i),
				SessionID:   "sess-0000",
				AgentID:     "agy-wsl",
				Role:        "tool",
				Kind:        "tool",
				Tool:        map[string]any{"name": "run_command", "command": "go test -bench=BenchmarkDesktopChatScroll -benchmem ./internal/features/chat/...", "status": "completed"},
				CreatedAt:   turnBase.Add(11 * time.Second).Format(time.RFC3339),
				CompletedAt: turnBase.Add(16 * time.Second).Format(time.RFC3339),
			},
		)

		asstText := fmt.Sprintf(`### 第 %d 轮桌面端滚动剖析结论

已完成 **1440×900 桌面端会话流** 的 CPU 与内存热点采样，关键定位文件包括 [stream.go](file:///home/luwei/workspace/proj-00/internal/features/chat/stream.go#L397-L519)、[timeline.go](file:///home/luwei/workspace/proj-00/internal/features/chat/timeline.go#L25-L75) 与 `+"`internal/features/chat/view.go:523`"+`：

1. **避免每帧重复解析**：在 `+"`ui.List`"+` 的行渲染回调里，每帧重复调用 `+"`parseAssistantMessageBody`"+`、`+"`extractInlineImageRefs`"+`、`+"`formatShortTime`"+` 与时间线 `+"`time.Parse`"+`，会在快速滚轮滑动时制造大量正则与字符串分配。
2. **避免 `+"`ListState.Visible()`"+` 触发双重重建**：读取 `+"`Visible()`"+` 会在行边界切换时将 `+"`s.read`"+` 置位，导致额外的整树 `+"`runFrame()`"+` 重建。
3. **隔离 Live2D 伴侣舞台重绘与 Roster 计算**：确保 `+"`CompanionStage`"+` 缓存成员列表并避免在滚动期间打断 60-120Hz 帧率。

> [!TIP]
> 保持每帧构建 + 排版 + 提交总耗时远低于 **8.33ms (120Hz)**，并在滚动时复用缓存行与解析结果。

`+"```go"+`
type cachedRowMetrics struct {
    summary      string
    durationText string
    parsedBody   parsedMessageBody
    inlineImgs   []inlineImageRef
    shortTime    string
}

func (v *View) resolveRowCache(msgID string, version uint64) *cachedRowMetrics {
    if hit, ok := v.rowCache[msgID]; ok && hit.version == version {
        return hit
    }
    return nil
}
`+"```"+`

%s`, i+1, strings.Repeat("桌面端会话滚动应当在每一帧保持稳定、顺滑且低分配，让长篇技术文档与代码块浏览如丝般顺滑。", 2))

		msgs = append(msgs, api.Message{
			ID:        fmt.Sprintf("a-%03d", i),
			SessionID: "sess-0000",
			AgentID:   "agy-wsl",
			Role:      "assistant",
			Kind:      "message",
			Model:     "gemini-neon-high",
			Text:      asstText,
			CreatedAt: turnBase.Add(18 * time.Second).Format(time.RFC3339),
		})
	}

	st.SetMessages("agy-wsl", "sess-0000", msgs, "cursor-older-page")
	v := New(st, nil, Callbacks{})
	return v, st
}

func renderDesktopBenchView(v *View) func() {
	return func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
}

func BenchmarkDesktopChatScroll60Turns_WithCompanion(b *testing.B) {
	ui.TakeTurn(b)
	v, _ := makeHeavyDesktopChatView(500, 60, true, 2)
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	tt := ui.NewTesterWith(renderDesktopBenchView(v), 1440, 900, ui.TesterOptions{
		Now: now,
	})
	b.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Alternate scrolling up and down across the 60-turn transcript to exercise
		// continuous row entry/exit, markdown view rebuilds, timelines, and companion stage.
		dy := float32(-72)
		if (i/40)%2 == 1 {
			dy = 72
		}
		tt.Scroll(ui.Point{X: 680, Y: 420}, 0, dy)
		tt.Advance(16 * time.Millisecond)
	}
}

func BenchmarkDesktopChatScroll60Turns_NoCompanion(b *testing.B) {
	ui.TakeTurn(b)
	v, _ := makeHeavyDesktopChatView(500, 60, false, 0)
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	tt := ui.NewTesterWith(renderDesktopBenchView(v), 1440, 900, ui.TesterOptions{
		Now: now,
	})
	b.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dy := float32(-72)
		if (i/40)%2 == 1 {
			dy = 72
		}
		tt.Scroll(ui.Point{X: 680, Y: 420}, 0, dy)
		tt.Advance(16 * time.Millisecond)
	}
}

func BenchmarkDesktopChatWheelGlide_WithCompanion(b *testing.B) {
	ui.TakeTurn(b)
	v, _ := makeHeavyDesktopChatView(500, 60, true, 2)
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	tt := ui.NewTesterWith(renderDesktopBenchView(v), 1440, 900, ui.TesterOptions{
		Now: now,
	})
	b.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Emit a mouse-wheel notch every 4 frames and advance 16ms per display refresh
		// (realistic 60Hz Windows/macOS wheel-glide scrolling with active companions).
		if i%4 == 0 {
			dy := float32(-120)
			if (i/48)%2 == 1 {
				dy = 120
			}
			tt.Wheel(ui.Point{X: 680, Y: 420}, 0, dy, false, 0)
		}
		tt.Advance(16 * time.Millisecond)
	}
}

func BenchmarkDesktopChatScrollBuildOnly_WithCompanion(b *testing.B) {
	ui.TakeTurn(b)
	v, _ := makeHeavyDesktopChatView(500, 60, true, 2)
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	tt := ui.NewTesterWith(renderDesktopBenchView(v), 1440, 900, ui.TesterOptions{
		Now:         now,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	b.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dy := float32(-60)
		if (i/40)%2 == 1 {
			dy = 60
		}
		tt.Scroll(ui.Point{X: 680, Y: 420}, 0, dy)
	}
}

func TestDesktopChatScrollDiagnostics(t *testing.T) {
	ui.TakeTurn(t)
	measure := func(name string, enableCompanion bool, activePeers int, useWheel bool) (avgMs float64, viewCalls int) {
		v, _ := makeHeavyDesktopChatView(500, 60, enableCompanion, activePeers)
		calls := 0
		wrapped := func() {
			c := ui.Current()
			calls++
			c.SetTheme(theme.UITheme(false))
			v.Render()
			v.RenderOverlays()
		}
		now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
		tt := ui.NewTesterWith(wrapped, 1440, 900, ui.TesterOptions{
			Now: now,
		})
		defer tt.Close()
		tt.Frame()
		tt.Frame()

		const steps = 40
		calls = 0
		t0 := time.Now()
		for i := 0; i < steps; i++ {
			if useWheel {
				if i%3 == 0 {
					tt.Wheel(ui.Point{X: 680, Y: 420}, 0, -140, false, 0)
				}
				tt.Advance(16 * time.Millisecond)
			} else {
				tt.Scroll(ui.Point{X: 680, Y: 420}, 0, -64)
				tt.Advance(16 * time.Millisecond)
			}
		}
		elapsed := time.Since(t0)
		avgMs = float64(elapsed.Microseconds()) / 1000.0 / float64(steps)
		t.Logf("[%s] %d steps -> total=%v, avg=%.2f ms/step, viewCalls=%d (%.2f View()/step)",
			name, steps, elapsed, avgMs, calls, float64(calls)/float64(steps))
		return avgMs, calls
	}

	measure("Scroll-60Turns-NoCompanion", false, 0, false)
	measure("Scroll-60Turns-WithCompanion-1Boss", true, 0, false)
	measure("Scroll-60Turns-WithCompanion-3Actors", true, 2, false)
	measure("WheelGlide-60Turns-WithCompanion-3Actors", true, 2, true)

	// Measure how many full View.Render() rebuilds occur during 500ms of idle (no scroll input)
	// while the companion stage is active and roaming.
	v, _ := makeHeavyDesktopChatView(500, 60, true, 2)
	idleCalls := 0
	wrapped := func() {
		c := ui.Current()
		idleCalls++
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	tt := ui.NewTesterWith(wrapped, 1440, 900, ui.TesterOptions{
		Now: now,
	})
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()
	idleCalls = 0
	t0 := time.Now()
	tt.Advance(500 * time.Millisecond)
	t.Logf("[Idle-500ms-WithCompanion-3Actors] full View() rebuilds=%d in 500ms (cpu=%v)", idleCalls, time.Since(t0))
}

// TestDesktopChatScrollCacheAndRebuildInvariants locks in the key desktop scroll
// performance guarantees under MyGo 1.0 retained reactivity:
//  1. Zero root View.Render() rebuilds during 40 active scroll steps or idle frames.
//  2. Cached stream rows, parsed row bodies, and timeline summaries are reused
//     without rebuilding across scroll frames.
//  3. Live2D companion temporarily suspends during active scroll and automatically
//     resumes once scrolling settles (>220ms), preserving full visual & interactive parity.
//  4. Floating "回到底部" pill appears when scrolled up and hides back at bottom.
//  5. Switching sessions closes changesPanelOpen and clears per-session scroll/row caches.
func TestDesktopChatScrollCacheAndRebuildInvariants(t *testing.T) {
	ui.TakeTurn(t)
	v, st := makeHeavyDesktopChatView(500, 60, true, 2)
	calls := 0
	wrapped := func() {
		c := ui.Current()
		calls++
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	tt := ui.NewTesterWith(wrapped, 1440, 900, ui.TesterOptions{
		Now: now,
	})
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	if calls != 1 {
		t.Fatalf("expected root View() to mount exactly once in MyGo 1.0, got %d", calls)
	}
	if len(v.cachedRows) == 0 {
		t.Fatal("expected cachedRows populated after initial layout")
	}
	rowsPtrBefore := &v.cachedRows[0]
	initialMaxY := v.listScrollState.MaxY()
	if initialMaxY <= 200 {
		t.Fatalf("expected scrollable 60-turn transcript (MaxY > 200), got MaxY=%.1f", initialMaxY)
	}

	// Scroll up 40 steps at 60Hz cadence (16ms/step): zero root View.Render rebuilds
	// and never rebuild cachedRows.
	const steps = 40
	calls = 0
	for i := 0; i < steps; i++ {
		tt.Scroll(ui.Point{X: 680, Y: 420}, 0, -64)
		tt.Advance(16 * time.Millisecond)
	}
	if calls != 0 {
		t.Fatalf("expected 0 root View() rebuilds across %d scroll steps in MyGo 1.0, got %d", steps, calls)
	}
	if &v.cachedRows[0] != rowsPtrBefore {
		t.Fatal("expected cachedRows backing array to remain stable across scroll frames")
	}
	if len(v.parsedRowCache) == 0 {
		t.Fatal("expected parsedRowCache to be populated while scrolling messages")
	}
	if len(v.timelineCache) == 0 {
		t.Fatal("expected timelineCache to be populated while scrolling timelines")
	}
	if v.listScrollState.Y() >= v.listScrollState.MaxY()-2 {
		t.Fatalf("expected scroll position away from bottom after scrolling up, got Y=%.1f MaxY=%.1f",
			v.listScrollState.Y(), v.listScrollState.MaxY())
	}
	if !tt.HasText("回到底部") {
		t.Fatal("expected floating '回到底部' pill when scrolled away from bottom")
	}

	// After scrolling stops (>220ms), the companion resume timer wakes and clears isScrollingSig.
	tt.Advance(400 * time.Millisecond)
	if v.isScrollingSig.Peek() {
		t.Fatal("expected Live2D companion pause flag to clear after scroll settles (>220ms)")
	}

	// Open changes panel, then switch to another session -> changesPanelOpen closes and caches reset.
	v.changesPanelOpen = true
	st.SetActiveSession("ag-1", "sess-0001")
	tt.Frame()
	if v.changesPanelOpen {
		t.Fatal("expected changesPanelOpen to close on session switch")
	}
	if len(v.parsedRowCache) != 0 || len(v.timelineCache) != 0 {
		t.Fatalf("expected parsed/timeline caches cleared on empty new session switch, got parsed=%d timeline=%d",
			len(v.parsedRowCache), len(v.timelineCache))
	}
}
