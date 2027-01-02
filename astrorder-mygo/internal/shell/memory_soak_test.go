package shell

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/live2d"
	"astrorder.dev/mygo/internal/perf"
	"astrorder.dev/mygo/internal/state"
)

func TestMemorySoakLive2DAndWorkbench(t *testing.T) {
	ui.TakeTurn(t)
	store := state.NewStore()
	now := time.Date(2026, 12, 28, 23, 20, 0, 0, time.UTC)

	agAgy := api.Agent{ID: "agy-wsl", Name: "Antigravity · WSL", Kind: "antigravity"}
	agCodex := api.Agent{ID: "codex-wsl", Name: "Codex · WSL", Kind: "codex"}
	proj := api.Project{ID: "proj-astrorder", ProjectID: "proj-astrorder", ProjectName: "astrorder", Workspace: "/home/luwei/workspace/glwlg/astrorder"}

	sessions := make([]api.Session, 0, 64)
	for i := 0; i < 64; i++ {
		ag := agAgy
		if i%2 == 1 {
			ag = agCodex
		}
		st := "idle"
		if i < 4 {
			st = "running"
		}
		sessions = append(sessions, api.Session{
			ID:        fmt.Sprintf("sess-%03d", i),
			AgentID:   ag.ID,
			Title:     fmt.Sprintf("工作会话 #%d", i),
			Workspace: proj.Workspace,
			Status:    st,
			UpdatedAt: now.Add(-time.Duration(i) * time.Minute).Format(time.RFC3339),
		})
	}

	store.ApplyBootstrap(api.BootstrapPayload{
		Agents:   []api.Agent{agAgy, agCodex},
		Projects: []api.Project{proj},
		Sessions: sessions,
	})
	store.SetActiveSession("agy-wsl", "sess-000")
	store.SetMessages("agy-wsl", "sess-000", []api.Message{
		{ID: "m1", Role: "user", Kind: "message", Text: "请排查内存占用为什么突然升高", CreatedAt: now.Format(time.RFC3339)},
		{ID: "m2", Role: "assistant", Kind: "message", Text: "正在排查 Live2D 与渲染帧缓存。\n\n```go\nfmt.Println(\"hello\")\n```", CreatedAt: now.Add(time.Second).Format(time.RFC3339)},
	}, "")

	wb := NewWorkbench(store, nil, perf.NewCollector(256))
	defer wb.Stop()

	tt := ui.NewTester(wb.View, 1800, 920)
	t.Cleanup(tt.Close)

	sample := func(tag string) runtime.MemStats {
		runtime.GC()
		debug.FreeOSMemory()
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		t.Logf("[%s] HeapAlloc=%.1fMB HeapInuse=%.1fMB HeapObjects=%d TotalAlloc=%.1fMB NumGC=%d",
			tag,
			float64(ms.HeapAlloc)/(1024*1024),
			float64(ms.HeapInuse)/(1024*1024),
			ms.HeapObjects,
			float64(ms.TotalAlloc)/(1024*1024),
			ms.NumGC,
		)
		return ms
	}

	// Phase 1: Chat + Live2D Companion Stage (60 frames)
	tt.Frame()
	_ = tt.Image()
	mChatStart := sample("chat-f1")
	for f := 0; f < 60; f++ {
		tt.Advance(33 * time.Millisecond)
		tt.Frame()
		if f%20 == 0 {
			_ = tt.Image()
		}
	}
	mChatEnd := sample("chat-f60")

	// Phase 2: Studio Floor with 64 sessions / 24 animated Live2D rigs (60 frames)
	wb.Navigate(state.RouteCollab, state.CollabTabStage)
	tt.Frame()
	_ = tt.Image()
	mStudioStart := sample("studio-f1")
	for f := 0; f < 60; f++ {
		tt.Advance(33 * time.Millisecond)
		tt.Frame()
		if f%20 == 0 {
			_ = tt.Image()
		}
	}
	mStudioEnd := sample("studio-f60")

	// Phase 3: Direct Live2D rig stress (5 characters x 60 frames)
	rigTester := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(12)).Children(func() {
			for i, ch := range live2d.AllCharacters {
				live2d.RenderRig(live2d.RigOptions{
					Key:       fmt.Sprintf("soak-%d", i),
					Character: ch,
					State:     live2d.StateWorking,
					Size:      160,
					ActorKey:  fmt.Sprintf("actor-%d", i),
				})
			}
		})
	}, 1000, 300)
	t.Cleanup(rigTester.Close)
	rigTester.Frame()
	_ = rigTester.Image()
	mRigStart := sample("rig-f1")
	for f := 0; f < 60; f++ {
		rigTester.Advance(16 * time.Millisecond)
		rigTester.Frame()
		if f%20 == 0 {
			_ = rigTester.Image()
		}
	}
	mRigEnd := sample("rig-f60")

	chatGrowthMB := float64(int64(mChatEnd.HeapAlloc)-int64(mChatStart.HeapAlloc)) / (1024 * 1024)
	studioGrowthMB := float64(int64(mStudioEnd.HeapAlloc)-int64(mStudioStart.HeapAlloc)) / (1024 * 1024)
	rigGrowthMB := float64(int64(mRigEnd.HeapAlloc)-int64(mRigStart.HeapAlloc)) / (1024 * 1024)
	chatAllocPerFrameMB := float64(mChatEnd.TotalAlloc-mChatStart.TotalAlloc) / (1024 * 1024) / 60.0
	studioAllocPerFrameMB := float64(mStudioEnd.TotalAlloc-mStudioStart.TotalAlloc) / (1024 * 1024) / 60.0
	t.Logf("Growth MB: chat=%.2f studio=%.2f rig=%.2f | Alloc/frame MB: chat=%.2f studio=%.2f",
		chatGrowthMB, studioGrowthMB, rigGrowthMB, chatAllocPerFrameMB, studioAllocPerFrameMB)

	if chatGrowthMB > 25 || studioGrowthMB > 25 || rigGrowthMB > 25 {
		t.Fatalf("unexpected steady-state heap growth (MB): chat=%.2f studio=%.2f rig=%.2f",
			chatGrowthMB, studioGrowthMB, rigGrowthMB)
	}
	if chatAllocPerFrameMB > 4.0 {
		t.Fatalf("chat per-frame allocation regression: %.2f MB/frame (expected <= 4.0 MB/frame)", chatAllocPerFrameMB)
	}
	if studioAllocPerFrameMB > 8.0 {
		t.Fatalf("studio per-frame allocation regression: %.2f MB/frame (expected <= 8.0 MB/frame)", studioAllocPerFrameMB)
	}
	assertCleanShellReactivity(t, tt)
	assertCleanShellReactivity(t, rigTester)
}
