package live2d

import (
	"fmt"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/theme"
	live2dres "astrorder.dev/mygo/resources/live2d"
)

func resolveLive2DSnapshotPath(t *testing.T, filename string) string {
	t.Helper()
	candidates := []string{
		strings.TrimSpace(os.Getenv("LIVE2D_AUDIT_SNAPSHOT_DIR")),
		"/home/luwei/.gemini/antigravity-cli/brain/3585f94c-84bd-49ef-8cab-8ae9a602189d/snapshots",
		"/home/luwei/.gemini/antigravity-cli/brain/78a07f0c-dbc2-4ab2-b671-878c20160d17/snapshots",
	}
	for _, dir := range candidates {
		if dir == "" {
			continue
		}
		if err := os.MkdirAll(dir, 0o755); err == nil {
			probe := filepath.Join(dir, ".write-probe-live2d")
			if err := os.WriteFile(probe, []byte("ok"), 0o600); err == nil {
				_ = os.Remove(probe)
				return filepath.Join(dir, filename)
			}
		}
	}
	return filepath.Join(t.TempDir(), filename)
}

func savePNG(t *testing.T, path string, tt *ui.Tester) {
	t.Helper()
	img := tt.Image()
	if img == nil {
		t.Fatalf("nil rendered image for %s", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode %s: %v", path, err)
	}
}

func TestAll5CharactersDecodeCleanly(t *testing.T) {
	var totalBytes int64
	var totalFiles int
	err := fs.WalkDir(live2dres.FS, ".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(p, ".webp") {
			return nil
		}
		raw, err := live2dres.FS.ReadFile(p)
		if err != nil {
			return err
		}
		totalBytes += int64(len(raw))
		totalFiles++
		return nil
	})
	if err != nil {
		t.Fatalf("walk embedded live2d FS: %v", err)
	}
	if totalFiles < 80 {
		t.Fatalf("expected >=80 embedded webp layer files, got %d", totalFiles)
	}
	if totalBytes >= 700*1024 {
		t.Fatalf("embedded live2d assets too large: %d bytes (limit 700KB)", totalBytes)
	}

	// Verify concurrent DecodeLayer calls across all 5 characters decode cleanly and cache bitmaps.
	var wg sync.WaitGroup
	for _, cid := range AllCharacters {
		spec := SpecFor(cid)
		paths := spec.Layers.AllPaths()
		if len(paths) < 15 {
			t.Fatalf("character %s has too few layers: %d", cid, len(paths))
		}
		for _, p := range paths {
			p := p
			wg.Add(1)
			go func() {
				defer wg.Done()
				bmp := DecodeLayer(p)
				if bmp == nil {
					t.Errorf("DecodeLayer(%q) returned nil", p)
					return
				}
				w, h := bmp.Size()
				if w <= 0 || h <= 0 {
					t.Errorf("DecodeLayer(%q) invalid dimensions %dx%d", p, w, h)
				}
			}()
		}
	}
	wg.Wait()
}

func TestCharacterForKeyAndDistinctAssignment(t *testing.T) {
	overrides := map[string]string{
		"session:agy::s1": "mochi",
	}
	if got := CharacterForKey("session:agy::s1", "antigravity", overrides); got != CharMochi {
		t.Fatalf("override not honored: got %q, want mochi", got)
	}
	if got := CharacterForKey("session:agy::s2", "antigravity", nil); got != CharStella {
		t.Fatalf("antigravity default = %q, want stella", got)
	}
	if got := CharacterForKey("session:codex::s3", "codex", nil); got != CharKuro {
		t.Fatalf("codex default = %q, want kuro", got)
	}
	if got := CharacterForKey("session:hermes::s4", "hermes", nil); got != CharSora {
		t.Fatalf("hermes default = %q, want sora", got)
	}

	// Squad of 4 same-backend agents should receive 4 distinct adorable characters!
	seeds := []ActorSeed{
		{Key: "boss", Name: "主控", AgentKind: "antigravity", IsBoss: true},
		{Key: "task:1", Name: "UI 设计走查", Role: "design", AgentKind: "antigravity"},
		{Key: "task:2", Name: "代码单测编译", Role: "build", AgentKind: "antigravity"},
		{Key: "task:3", Name: "资料检索调研", Role: "research", AgentKind: "antigravity"},
	}
	assigned := AssignDistinctCharacters(seeds, nil)
	uniq := make(map[CharacterID]bool)
	for _, s := range seeds {
		c := assigned[s.Key]
		if c == "" {
			t.Fatalf("missing assignment for %s", s.Key)
		}
		uniq[c] = true
	}
	if len(uniq) != len(seeds) {
		t.Fatalf("expected %d distinct characters, got %v", len(seeds), assigned)
	}
}

func TestRigPausedGazeAndImpulseRender(t *testing.T) {
	fixed := time.Date(2026, 12, 28, 14, 30, 0, 0, time.UTC)
	tt := ui.NewTester(func(c *ui.Context) {
		pal := theme.For(false)
		ui.Row(c).Fill().Padding(16, 16).Gap(12).Background(pal.CanvasBg).Children(func() {
			RenderRig(c, RigOptions{
				Key:        "test-paused",
				ActorKey:   "a1",
				Character:  CharStella,
				State:      StateIdle,
				Framing:    FramingFull,
				Size:       118,
				Paused:     true,
				DropShadow: true,
				FixedNow:   fixed,
			})
			RenderRig(c, RigOptions{
				Key:        "test-gaze-impulse",
				ActorKey:   "a2",
				Character:  CharKuro,
				State:      StateWorking,
				Framing:    FramingFull,
				Size:       118,
				ImpulseAt:  fixed.Add(-200 * time.Millisecond),
				Talking:    true,
				HasPointer: true,
				PointerX:   105,
				PointerY:   24,
				FixedNow:   fixed,
			})
			RenderRig(c, RigOptions{
				Key:       "test-bust",
				ActorKey:  "a3",
				Character: CharMochi,
				State:     StateHappy,
				Framing:   FramingBust,
				Size:      56,
				FixedNow:  fixed,
			})
		})
	}, 420, 180)
	tt.Frame()
	if tt.Image() == nil {
		t.Fatalf("expected rendered rig image")
	}
}

func TestCompanionStageInteractions(t *testing.T) {
	stage := NewCompanionStage()
	collapsed := false
	paused := false
	skins := map[string]string{}
	var pickedActor, pickedChar string
	var studioOpened, swarmOpened bool
	var jumpedAgent, jumpedSession string

	props := func() CompanionProps {
		return CompanionProps{
			Session: api.Session{
				ID:            "sess-main",
				AgentID:       "agy-wsl",
				Title:         "Live2D 原生渲染联调",
				Workspace:     "/workspace/astrorder",
				ProjectName:   "Astrorder",
				Status:        "running",
				SelectedModel: "gemini-neon-xhigh",
			},
			Agent: api.Agent{ID: "agy-wsl", Kind: "antigravity", Name: "Antigravity"},
			Agents: map[string]api.Agent{
				"agy-wsl":     {ID: "agy-wsl", Kind: "antigravity", Name: "Antigravity"},
				"codex-local": {ID: "codex-local", Kind: "codex", Name: "Codex"},
			},
			Tasks: []api.Task{
				{ID: "tk-work", SessionID: "sess-main", AgentID: "agy-wsl", Kind: "subagent", Title: "渲染核验子代理", Status: "running"},
				{ID: "tk-idle", SessionID: "sess-main", AgentID: "agy-wsl", Kind: "subagent", Title: "已结束的旧子代理", Status: "completed"},
			},
			AllSessions: map[string]api.Session{
				"codex-local::sess-peer": {
					ID:          "sess-peer",
					AgentID:     "codex-local",
					Title:       "审批门禁复核",
					Workspace:   "/workspace/astrorder",
					ProjectName: "Astrorder",
					Status:      "waiting_approval",
				},
				"codex-local::sess-idle-peer": {
					ID:          "sess-idle-peer",
					AgentID:     "codex-local",
					Title:       "空闲隐藏会话",
					Workspace:   "/workspace/astrorder",
					ProjectName: "Astrorder",
					Status:      "idle",
				},
			},
			AvailW:    1440,
			AvailH:    860,
			Collapsed: collapsed,
			Paused:    paused,
			Skins:     skins,
			OnToggleCollapsed: func(next bool) {
				collapsed = next
			},
			OnTogglePaused: func(next bool) {
				paused = next
			},
			OnPickSkin: func(actorKey, charID string) {
				pickedActor, pickedChar = actorKey, charID
				skins[actorKey] = charID
			},
			OnOpenStudio: func() {
				studioOpened = true
			},
			OnOpenSession: func(agentID, sessionID string) {
				jumpedAgent, jumpedSession = agentID, sessionID
			},
			OnOpenSwarmPanel: func() {
				swarmOpened = true
			},
		}
	}

	tt := ui.NewTester(func(c *ui.Context) {
		pal := theme.For(false)
		c.SetTheme(theme.UITheme(false))
		ui.Box(c).Fill().Background(pal.CanvasBg).Children(func() {
			stage.Render(c, pal, props())
		})
	}, 1440, 860)
	tt.Frame()

	// Active companions must appear; idle/completed ones must be hidden.
	if tt.HasText("已结束的旧子代理") || tt.HasText("空闲隐藏会话") {
		t.Fatalf("idle/completed companions should be hidden from stage, texts=%v", tt.Texts())
	}
	if !tt.HasText("Antigravity") || !tt.HasText("审批门禁复核") {
		t.Fatalf("expected active boss & approval peer on stage, texts=%v", tt.Texts())
	}

	// Click peer companion -> opens mini-card with 打开会话, skin selector, treats & toolbar.
	if err := tt.Click("小伙伴 审批门禁复核"); err != nil {
		t.Fatalf("click peer companion: %v", err)
	}
	tt.Frame()
	if !tt.HasText("切换 Live2D 形象") || !tt.HasText("投喂加餐") {
		t.Fatalf("expected mini-card sections open, texts=%v", tt.Texts())
	}

	// Click 打开会话 -> calls OnOpenSession.
	if err := tt.Click("打开会话"); err != nil {
		t.Fatalf("click 打开会话: %v", err)
	}
	if jumpedAgent != "codex-local" || jumpedSession != "sess-peer" {
		t.Fatalf("OnOpenSession = (%q, %q), want (codex-local, sess-peer)", jumpedAgent, jumpedSession)
	}

	// Click 切换形象 柴宝 -> calls OnPickSkin.
	if err := tt.Click("切换形象 柴宝"); err != nil {
		t.Fatalf("click 切换形象 柴宝: %v", err)
	}
	if pickedChar != string(CharMochi) || pickedActor == "" {
		t.Fatalf("OnPickSkin = (%q, %q), want (_, mochi)", pickedActor, pickedChar)
	}

	// Click 投喂 冰美式 -> switches companion into happy celebration state!
	if err := tt.Click("投喂 冰美式"); err != nil {
		t.Fatalf("click 投喂 冰美式: %v", err)
	}
	tt.Frame()
	if !tt.HasText("开心ing") {
		t.Fatalf("expected happy state pill after treat, texts=%v", tt.Texts())
	}

	// Click 查看工位大厅 & 查看子代理.
	if err := tt.Click("查看工位大厅"); err != nil {
		t.Fatalf("click 查看工位大厅: %v", err)
	}
	if !studioOpened {
		t.Fatalf("expected OnOpenStudio callback")
	}
	if err := tt.Click("查看子代理"); err != nil {
		t.Fatalf("click 查看子代理: %v", err)
	}
	if !swarmOpened {
		t.Fatalf("expected OnOpenSwarmPanel callback")
	}

	// Toggle pause.
	if err := tt.Click("暂停动效"); err != nil {
		t.Fatalf("click 暂停动效: %v", err)
	}
	if !paused {
		t.Fatalf("expected paused=true after clicking 暂停动效")
	}

	// Collapse stage -> compact Braun reopen pill ("小剧场") appears.
	if err := tt.Click("收起小剧场"); err != nil {
		t.Fatalf("click 收起小剧场: %v", err)
	}
	tt.Frame()
	if !collapsed || !tt.HasText("小剧场") {
		t.Fatalf("expected collapsed reopen pill, collapsed=%v texts=%v", collapsed, tt.Texts())
	}

	// Re-expand stage with 1 click!
	if err := tt.Click("展开工位小剧场"); err != nil {
		t.Fatalf("click 展开工位小剧场: %v", err)
	}
	tt.Frame()
	if collapsed {
		t.Fatalf("expected stage re-expanded")
	}
}

func TestVisualAuditAll5CharactersSnapshot(t *testing.T) {
	fixed := time.Date(2026, 12, 28, 14, 30, 1, 200_000_000, time.UTC)
	states := []struct {
		State MascotState
		Label string
	}{
		{StateWorking, "working · 干活中"},
		{StateIdle, "idle · 待命"},
		{StateApproval, "approval · 待审批"},
		{StateHappy, "happy · 投喂开心"},
	}

	tt := ui.NewTester(func(c *ui.Context) {
		pal := theme.For(false)
		c.SetTheme(theme.UITheme(false))
		ui.Column(c).Fill().Padding(18, 22).Gap(12).Background(pal.CanvasBg).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Text(c, "Astrorder MyGo · Live2D 全 5 角色原生 GPU 骨骼渲染走查").
					FontSize(16).FontWeight(750).TextColor(pal.Ink)
				ui.Box(c).Grow(1)
				ui.Text(c, "stella · kuro · sora · mochi · stella_classic").
					Font("monospace").FontSize(11.5).TextColor(pal.Muted)
			})

			// Column headers
			ui.Row(c).FillWidth().Gap(12).Padding(0, 0, 0, 126).Children(func() {
				for _, cid := range AllCharacters {
					sp := SpecFor(cid)
					ui.Column(c).Grow(1).AlignItems(ui.Center).Gap(2).Children(func() {
						ui.Text(c, sp.Label).FontSize(12.5).FontWeight(700).TextColor(pal.Ink).SingleLine()
						ui.Text(c, string(cid)).Font("monospace").FontSize(10.5).TextColor(pal.Muted).SingleLine()
					})
				}
			})

			// 4 state rows x 5 characters
			for _, st := range states {
				st := st
				ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Width(114).Shrink(0).Children(func() {
						ui.Text(c, st.Label).FontSize(11.5).FontWeight(650).TextColor(pal.Muted).SingleLine()
					})
					for _, cid := range AllCharacters {
						cid := cid
						ui.Box(c).
							Grow(1).
							Height(148).
							Radius(14).
							Background(pal.CardBg).
							Border(1, pal.Border).
							Center().
							Children(func() {
								RenderRig(c, RigOptions{
									Key:        fmt.Sprintf("audit-%s-%s", cid, st.State),
									ActorKey:   string(cid) + ":" + string(st.State),
									Character:  cid,
									State:      st.State,
									Framing:    FramingFull,
									Size:       134,
									DropShadow: true,
									HasPointer: st.State == StateIdle,
									PointerX:   98,
									PointerY:   38,
									FixedNow:   fixed,
								})
							})
					}
				})
			}

			// Bust framing portrait row
			ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Width(114).Shrink(0).Children(func() {
					ui.Text(c, "bust · 头像特写").FontSize(11.5).FontWeight(650).TextColor(pal.Orange).SingleLine()
				})
				for _, cid := range AllCharacters {
					cid := cid
					ui.Row(c).
						Grow(1).
						Height(78).
						Padding(8, 12).
						Gap(10).
						AlignItems(ui.Center).
						Justify(ui.Center).
						Radius(14).
						Background(pal.CardBg).
						Border(1, pal.Border).
						Children(func() {
							ui.Box(c).Size(60, 60).Radius(12).Background(pal.WellBg).Border(1, pal.BorderStrong).Center().Children(func() {
								RenderRig(c, RigOptions{
									Key:       "audit-bust-" + string(cid),
									ActorKey:  "bust:" + string(cid),
									Character: cid,
									State:     StateIdle,
									Framing:   FramingBust,
									Size:      58,
									FixedNow:  fixed,
								})
							})
							ui.Text(c, SpecFor(cid).ShortLabel).FontSize(12).FontWeight(700).TextColor(pal.Ink).SingleLine()
						})
				}
			})
		})
	}, 1160, 820)
	tt.Frame()
	tt.Frame()

	outPath := resolveLive2DSnapshotPath(t, "audit_live2d_all5.png")
	savePNG(t, outPath, tt)
}

func TestVisualAuditCompanionStageSnapshot(t *testing.T) {
	fixed := time.Date(2026, 12, 28, 14, 30, 1, 200_000_000, time.UTC)
	stage := NewCompanionStage()
	skins := map[string]string{}

	props := CompanionProps{
		Session: api.Session{
			ID:            "sess-main",
			AgentID:       "agy-wsl",
			Title:         "星序原生 Live2D 联调",
			Workspace:     "/workspace/astrorder",
			ProjectName:   "Astrorder MyGo",
			Status:        "running",
			SelectedModel: "gemini-neon-xhigh",
		},
		Agent: api.Agent{ID: "agy-wsl", Kind: "antigravity", Name: "Antigravity"},
		Agents: map[string]api.Agent{
			"agy-wsl":     {ID: "agy-wsl", Kind: "antigravity", Name: "Antigravity"},
			"codex-local": {ID: "codex-local", Kind: "codex", Name: "Codex"},
			"hermes-bot":  {ID: "hermes-bot", Kind: "hermes", Name: "Hermes"},
		},
		Tasks: []api.Task{
			{ID: "tk-1", SessionID: "sess-main", AgentID: "codex-local", Kind: "subagent", Title: "代码单测编译", Status: "running"},
		},
		AllSessions: map[string]api.Session{
			"hermes-bot::sess-appr": {
				ID:            "sess-appr",
				AgentID:       "hermes-bot",
				Title:         "发布门禁审批",
				Workspace:     "/workspace/astrorder",
				ProjectName:   "Astrorder MyGo",
				Status:        "waiting_approval",
				SelectedModel: "claude-sonnet-4",
			},
		},
		AvailW:           1440,
		AvailH:           860,
		Skins:            skins,
		OnPickSkin:       func(k, v string) { skins[k] = v },
		OnOpenStudio:     func() {},
		OnOpenSession:    func(a, s string) {},
		OnOpenSwarmPanel: func() {},
		FixedNow:         fixed,
	}

	// Pre-open the floating Braun mini-card on the main boss companion for visual verification.
	stage.SelectActor("session:agy-wsl::sess-main")

	tt := ui.NewTester(func(c *ui.Context) {
		pal := theme.For(false)
		c.SetTheme(theme.UITheme(false))
		ui.Box(c).Fill().Background(pal.CanvasBg).Children(func() {
			// Simulated Chat View layout (60px header + centered messages + bottom composer)
			ui.Column(c).Fill().Children(func() {
				// 60px top header
				ui.Row(c).FillWidth().Height(60).Padding(0, 24).AlignItems(ui.Center).Gap(10).
					Background(pal.SidebarBg).BorderWidth(0, 0, 1, 0).BorderColor(pal.Border).Shrink(0).
					Children(func() {
						theme.StatusDot(c, pal.Orange, 8)
						ui.Text(c, "星序原生 Live2D 联调").FontSize(15).FontWeight(700).TextColor(pal.Ink)
						ui.Text(c, "Antigravity · gemini-neon-xhigh").Font("monospace").FontSize(11.5).TextColor(pal.Muted)
					})

				// Centered chat reading stream (leaving open right margin for companions!)
				ui.Column(c).Grow(1).FillWidth().AlignItems(ui.Center).Padding(24, 24).Gap(16).Children(func() {
					ui.Column(c).Width(820).Gap(14).Children(func() {
						ui.Box(c).Padding(12, 16).Radius(14).Background(pal.UserBubbleBg).Border(1, pal.UserBubbleBorder).Children(func() {
							ui.Text(c, "帮我把 5 个角色的 Live2D 小精灵与右侧工位小剧场移植到 MyGo 原生 GPU 渲染器中。").
								FontSize(14).TextColor(pal.Ink).Wrap()
						})
						ui.Column(c).Padding(14, 16).Radius(14).Background(pal.CardBg).Border(1, pal.Border).Gap(8).Children(func() {
							ui.Text(c, "已完成全 5 角色分层 WebP 资源内嵌、60fps GPU 骨骼渲染器与右侧无框工位小剧场！").
								FontSize(14).FontWeight(650).TextColor(pal.Ink).Wrap()
							ui.Text(c, "• 支持天降翼、小墨、云雀、柴宝、暖白全套分层骨骼（翅膀/尾巴/兽耳/呆毛/眼神追踪/眨眼/口型/VFX）。\n• 点击右侧任意小精灵可触发弹簧戳一戳并弹出名片：一键换装、投喂加餐、暂停动效与跳转工位大厅。").
								FontSize(13).TextColor(pal.Muted).Wrap()
						})
					})
				})

				// Bottom composer bar (128px tall)
				ui.Row(c).FillWidth().Justify(ui.Center).Padding(0, 24, 18, 24).Shrink(0).Children(func() {
					ui.Box(c).Width(820).Height(112).Padding(14, 16).Radius(16).Background(pal.CardBg).Border(1, pal.BorderStrong).Children(func() {
						ui.Text(c, "向 Antigravity 发送指令…（右侧小剧场位于输入框上方空白处，零遮挡）").
							FontSize(13).TextColor(pal.Subtle)
					})
				})
			})

			// Mount the Chat right-side floating Live2D Companion Stage!
			stage.Render(c, pal, props)
		})
	}, 1440, 860)
	tt.Frame()
	tt.Frame()

	if !tt.HasText("切换 Live2D 形象") || !tt.HasText("投喂加餐") || !tt.HasText("进入工位大厅") {
		t.Fatalf("companion stage audit snapshot missing mini-card content, texts=%v", tt.Texts())
	}

	outPath := resolveLive2DSnapshotPath(t, "audit_live2d_companion_stage.png")
	savePNG(t, outPath, tt)
}
