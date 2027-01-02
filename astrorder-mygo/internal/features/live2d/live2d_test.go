package live2d

import (
	"fmt"
	"image/png"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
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

func assertCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) != 0 {
		t.Fatalf("unexpected untracked reads: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) != 0 {
		t.Fatalf("unexpected owned writes: %v", got)
	}
	if got := tt.StaticEffects(); len(got) != 0 {
		t.Fatalf("unexpected static effects: %v", got)
	}
}

func TestRigPausedGazeAndImpulseRender(t *testing.T) {
	ui.TakeTurn(t)
	fixed := time.Date(2026, 12, 28, 14, 30, 0, 0, time.UTC)
	tt := ui.NewTester(func() {
		pal := theme.For(false)
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(16, 16), style.Gap(12), style.Background(pal.CanvasBg)).Children(func() {
			RenderRig(RigOptions{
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
			RenderRig(RigOptions{
				Key:        "test-gaze-walking",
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
				Facing:     -1,
				Moving:     true,
				DropShadow: true,
				FixedNow:   fixed,
			})
			RenderRig(RigOptions{
				Key:        "test-dragging",
				ActorKey:   "a3",
				Character:  CharSora,
				State:      StateHappy,
				Framing:    FramingFull,
				Size:       118,
				Facing:     1,
				Dragging:   true,
				DropShadow: true,
				FixedNow:   fixed,
			})
			RenderRig(RigOptions{
				Key:       "test-bust",
				ActorKey:  "a4",
				Character: CharMochi,
				State:     StateHappy,
				Framing:   FramingBust,
				Size:      56,
				FixedNow:  fixed,
			})
		})
	}, 560, 180)
	t.Cleanup(tt.Close)
	tt.Frame()
	if tt.Image() == nil {
		t.Fatalf("expected rendered rig image")
	}
	assertCleanReactive(t, tt)
}

func TestBuildRosterFiltersGhostAndDuplicateCompanions(t *testing.T) {
	now := time.Date(2026, 12, 28, 15, 0, 0, 0, time.UTC)
	recentTS := now.Add(-15 * time.Minute).Format(time.RFC3339)
	staleRFC := now.Add(-30 * time.Hour).Format(time.RFC3339)
	staleSQLite := now.Add(-48 * time.Hour).Format("2006-01-02 15:04:05")

	stage := NewCompanionStage()
	sw := &api.SessionSwarm{Active: true}
	sw.Members = []struct {
		Name  string `json:"name"`
		Role  string `json:"role,omitempty"`
		State string `json:"state"`
		Model string `json:"model,omitempty"`
	}{
		{Name: "coordinator", Role: "Coordinator", State: "working"},
		{Name: "Coordinator", Role: "Boss", State: "running"},
		{Name: "worker-waiting", Role: "Idle Bot", State: "waiting"},
		{Name: "worker-stopped", Role: "Stopped Bot", State: "stopped"},
		{Name: "worker-live", Role: "Build Worker", State: "working", Model: "gemini-neon"},
	}

	props := CompanionProps{
		Session: api.Session{
			ID:          "sess-main",
			AgentID:     "agy-wsl",
			Title:       "主控开发会话",
			Workspace:   "/workspace/astrorder",
			ProjectName: "Astrorder",
			Status:      "running",
		},
		Agent: api.Agent{ID: "agy-wsl", Kind: "antigravity", Name: "Antigravity"},
		Agents: map[string]api.Agent{
			"agy-wsl":     {ID: "agy-wsl", Kind: "antigravity", Name: "Antigravity"},
			"codex-local": {ID: "codex-local", Kind: "codex", Name: "Codex"},
		},
		Swarm: sw,
		Tasks: []api.Task{
			{ID: "tk-fresh", SessionID: "sess-main", AgentID: "agy-wsl", Kind: "subagent", Title: "活跃子任务", Status: "running", UpdatedAt: recentTS},
			{ID: "tk-done", SessionID: "sess-main", AgentID: "agy-wsl", Kind: "subagent", Title: "已完成任务", Status: "completed", UpdatedAt: recentTS},
			{ID: "tk-stale", SessionID: "sess-main", AgentID: "agy-wsl", Kind: "subagent", Title: "僵尸旧任务", Status: "running", UpdatedAt: staleSQLite},
		},
		AllSessions: map[string]api.Session{
			// Ephemeral / hidden rail sessions from OTHER sessions must NEVER appear!
			"agy-wsl::ghost-research": {
				ID: "ghost-research", AgentID: "agy-wsl", Title: "@research 代码检索",
				Workspace: "/workspace/astrorder", ProjectName: "Astrorder",
				Status: "running", Ephemeral: true, UpdatedAt: recentTS,
			},
			"agy-wsl::ghost-self": {
				ID: "ghost-self", AgentID: "agy-wsl", Title: "@self 深度排障",
				Workspace: "/workspace/astrorder", ProjectName: "Astrorder",
				Status: "running", Ephemeral: true, UpdatedAt: recentTS,
			},
			"agy-wsl::ghost-swarm": {
				ID: "ghost-swarm", AgentID: "agy-wsl", Title: "@swarm worker",
				Workspace: "/workspace/astrorder", ProjectName: "Astrorder",
				Status: "running", Ephemeral: true, UpdatedAt: recentTS,
			},
			"agy-wsl::ghost-side": {
				ID: "ghost-side", AgentID: "agy-wsl", Title: "[侧边聊天]",
				Workspace: "/workspace/astrorder", ProjectName: "Astrorder",
				Status: "running", UpdatedAt: recentTS,
			},
			"agy-wsl::ghost-other-child": {
				ID: "ghost-other-child", AgentID: "agy-wsl", Title: "@deploy-helper",
				ParentSessionID: "some-other-session",
				Workspace:       "/workspace/astrorder", ProjectName: "Astrorder",
				Status: "running", UpdatedAt: recentTS,
			},
			// Stale ephemeral child of current session (>24h) must be skipped!
			"agy-wsl::stale-child": {
				ID: "stale-child", AgentID: "agy-wsl", Title: "@noosphere-old",
				ParentSessionID: "sess-main", Ephemeral: true,
				Workspace: "/workspace/astrorder", Status: "running", UpdatedAt: staleRFC,
			},
			// Unbound & readonly children must be skipped!
			"agy-wsl::unbound-child": {
				ID: "unbound-child", AgentID: "agy-wsl", Title: "已解绑子会话",
				ParentSessionID: "sess-main", ControlState: "unbound",
				Workspace: "/workspace/astrorder", Status: "running", UpdatedAt: recentTS,
			},
			"agy-wsl::readonly-child": {
				ID: "readonly-child", AgentID: "agy-wsl", Title: "只读子会话",
				ParentSessionID: "sess-main", ControlState: "readonly",
				Workspace: "/workspace/astrorder", Status: "running", UpdatedAt: recentTS,
			},
			// Genuine active same-project peer MUST be kept!
			"codex-local::real-peer": {
				ID: "real-peer", AgentID: "codex-local", Title: "真实同行会话",
				Workspace: "/workspace/astrorder", ProjectName: "Astrorder",
				Status: "waiting_approval", UpdatedAt: recentTS,
			},
		},
	}

	roster := stage.buildRoster(props, now)
	names := make(map[string]bool, len(roster))
	for _, a := range roster {
		names[a.Name] = true
	}

	// Must contain ONLY: boss + worker-live + 活跃子任务 + 真实同行会话 (4 total).
	wantPresent := []string{"主控开发会话", "worker-live", "活跃子任务", "真实同行会话"}
	for _, w := range wantPresent {
		if !names[w] {
			t.Errorf("expected %q in roster, got roster=%+v", w, roster)
		}
	}
	wantAbsent := []string{
		"coordinator", "Coordinator", "worker-waiting", "worker-stopped",
		"已完成任务", "僵尸旧任务",
		"@research 代码检索", "@self 深度排障", "@swarm worker", "[侧边聊天]",
		"@deploy-helper", "@noosphere-old", "已解绑子会话", "只读子会话",
	}
	for _, a := range wantAbsent {
		if names[a] {
			t.Errorf("ghost/duplicate companion %q should have been filtered out, got roster=%+v", a, roster)
		}
	}
	if len(roster) != 4 {
		t.Fatalf("expected exactly 4 clean roster entries, got %d: %+v", len(roster), roster)
	}
}

func TestWideCanvasBalancesBothWhitespaceZonesWithoutOverlap(t *testing.T) {
	ui.TakeTurn(t)
	fixed := time.Date(2026, 12, 28, 15, 0, 0, 0, time.UTC)
	stage := NewCompanionStage()

	props := CompanionProps{
		Session: api.Session{
			ID: "sess-main", AgentID: "agy-wsl", Title: "宽屏主控",
			Workspace: "/workspace/astrorder", ProjectName: "Astrorder", Status: "running",
		},
		Agent: api.Agent{ID: "agy-wsl", Kind: "antigravity", Name: "Antigravity"},
		Agents: map[string]api.Agent{
			"agy-wsl":     {ID: "agy-wsl", Kind: "antigravity", Name: "Antigravity"},
			"codex-local": {ID: "codex-local", Kind: "codex", Name: "Codex"},
			"hermes-bot":  {ID: "hermes-bot", Kind: "hermes", Name: "Hermes"},
		},
		Tasks: []api.Task{
			{ID: "tk-1", SessionID: "sess-main", AgentID: "codex-local", Kind: "subagent", Title: "左侧单测精灵", Status: "running"},
			{ID: "tk-2", SessionID: "sess-main", AgentID: "agy-wsl", Kind: "subagent", Title: "左侧文档精灵", Status: "running"},
		},
		AllSessions: map[string]api.Session{
			"hermes-bot::peer-1": {
				ID: "peer-1", AgentID: "hermes-bot", Title: "右侧审批精灵",
				Workspace: "/workspace/astrorder", ProjectName: "Astrorder", Status: "waiting_approval",
			},
		},
		AvailW:   1920,
		AvailH:   960,
		ReadingW: 1280,
		FixedNow: fixed,
	}

	tt := ui.NewTester(func() {
		c := ui.Current()
		pal := theme.For(false)
		c.SetTheme(theme.UITheme(false))
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(pal.CanvasBg)).Children(func() {
			stage.Render(pal, props)
		})
	}, 1920, 960)
	t.Cleanup(tt.Close)
	tt.Frame()

	roster := stage.buildRoster(props, fixed)
	if len(roster) != 4 {
		t.Fatalf("expected 4 companions, got %d", len(roster))
	}

	leftCount, rightCount := 0, 0
	type rectBox struct {
		key        string
		x, y, w, h float32
	}
	var boxes []rectBox

	// Reading column spans [320 .. 1600] on 1920px canvas with ReadingW=1280.
	const contentLeft float32 = 320
	const contentRight float32 = 1600

	for _, actor := range roster {
		body := stage.bodies[actor.Key]
		if body == nil || !body.Initialized {
			t.Fatalf("missing initialized body for %s", actor.Key)
		}
		_, boxW, boxH := actorFigureSize(actor.Variant, 960)
		boxes = append(boxes, rectBox{actor.Key, body.X, body.Y, boxW, boxH})

		switch body.ZoneSide {
		case "left":
			leftCount++
			if body.X < 12 || body.X+boxW > contentLeft-8 {
				t.Errorf("left companion %s [%.1f..%.1f] overlaps chat reading column [%.0f..%.0f]", actor.Key, body.X, body.X+boxW, contentLeft, contentRight)
			}
		case "right":
			rightCount++
			if body.X < contentRight+8 || body.X+boxW > 1920-10 {
				t.Errorf("right companion %s [%.1f..%.1f] overlaps chat reading column [%.0f..%.0f]", actor.Key, body.X, body.X+boxW, contentLeft, contentRight)
			}
		default:
			t.Errorf("unexpected zoneSide %q for %s", body.ZoneSide, actor.Key)
		}
	}

	if leftCount == 0 || rightCount == 0 {
		t.Fatalf("expected companions balanced across BOTH left and right whitespace zones, got left=%d right=%d", leftCount, rightCount)
	}

	// Verify zero pair overlaps!
	for i := 0; i < len(boxes); i++ {
		for j := i + 1; j < len(boxes); j++ {
			a, b := boxes[i], boxes[j]
			if boxesOverlap(a.x, a.y, a.w, a.h, b.x, b.y, b.w, b.h, 0) {
				t.Errorf("companions %s (%.1f,%.1f %.0fx%.0f) and %s (%.1f,%.1f %.0fx%.0f) overlap!",
					a.key, a.x, a.y, a.w, a.h, b.key, b.x, b.y, b.w, b.h)
			}
		}
	}
	assertCleanReactive(t, tt)
}

func TestStepRoamPhysicsMovesAndRespectsPaused(t *testing.T) {
	now := time.Date(2026, 12, 28, 15, 0, 0, 0, time.UTC)
	stage := NewCompanionStage()
	props := CompanionProps{
		Session: api.Session{
			ID: "sess-main", AgentID: "agy-wsl", Title: "漫游测试",
			Workspace: "/workspace/astrorder", Status: "running",
		},
		Agent:  api.Agent{ID: "agy-wsl", Kind: "antigravity", Name: "Antigravity"},
		Tasks:  []api.Task{{ID: "tk-1", SessionID: "sess-main", AgentID: "agy-wsl", Kind: "subagent", Title: "伴游小墨", Status: "running"}},
		AvailW: 1920, AvailH: 960, ReadingW: 1280,
	}
	geom := computeStageGeometry(1920, 960, 1280)
	roster := stage.buildRoster(props, now)
	stage.syncRoamBodies(roster, geom)

	bossKey := roster[0].Key
	boss := stage.bodies[bossKey]
	startX, startY := boss.X, boss.Y

	// When paused=true, companion MUST NOT move at all!
	for step := 1; step <= 40; step++ {
		stage.stepRoamPhysics(roster, geom, now.Add(time.Duration(step)*33*time.Millisecond), true)
	}
	if boss.X != startX || boss.Y != startY || boss.Moving {
		t.Fatalf("paused companion should stay completely frozen: start=(%.1f,%.1f) got=(%.1f,%.1f) moving=%v",
			startX, startY, boss.X, boss.Y, boss.Moving)
	}

	// Unpaused: step 3.5 seconds at 33ms ticks -> WaitSec expires and companion strolls cleanly inside right whitespace!
	cur := now
	movedDistance := 0.0
	prevX, prevY := boss.X, boss.Y
	sawMoving := false
	for step := 0; step < 110; step++ {
		cur = cur.Add(33 * time.Millisecond)
		stage.stepRoamPhysics(roster, geom, cur, false)
		movedDistance += math.Hypot(float64(boss.X-prevX), float64(boss.Y-prevY))
		prevX, prevY = boss.X, boss.Y
		if boss.Moving {
			sawMoving = true
		}
		_, boxW, boxH := actorFigureSize(roster[0].Variant, geom.H)
		rightZone, _ := computeWhitespaceZones(geom, boxW, boxH)
		if !isInsideZone(boss.X, boss.Y, rightZone, 1) {
			t.Fatalf("roaming boss wandered outside right whitespace zone: pos=(%.1f,%.1f) zone=%+v", boss.X, boss.Y, rightZone)
		}
	}
	if !sawMoving || movedDistance < 20 {
		t.Fatalf("expected unpaused companion to stroll across waypoints, sawMoving=%v dist=%.1f", sawMoving, movedDistance)
	}
}

func TestDragAndDropCrossSidePinningAndHomeReturn(t *testing.T) {
	ui.TakeTurn(t)
	stage := NewCompanionStage()
	props := CompanionProps{
		Session: api.Session{
			ID: "sess-main", AgentID: "agy-wsl", Title: "拖拽体验",
			Workspace: "/workspace/astrorder", Status: "running",
		},
		Agent:    api.Agent{ID: "agy-wsl", Kind: "antigravity", Name: "Antigravity"},
		AvailW:   1920,
		AvailH:   960,
		ReadingW: 1280,
		Paused:   true, // Pause ambient walk during deterministic drag verification
	}

	tt := ui.NewTester(func() {
		c := ui.Current()
		pal := theme.For(false)
		c.SetTheme(theme.UITheme(false))
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(pal.CanvasBg)).Children(func() {
			stage.Render(pal, props)
		})
	}, 1920, 960)
	t.Cleanup(tt.Close)
	tt.Frame()

	bossKey := "session:agy-wsl::sess-main"
	boss := stage.bodies[bossKey]
	if boss == nil {
		t.Fatalf("expected initialized boss body")
	}
	if boss.ZoneSide != "right" {
		t.Fatalf("boss initial zoneSide = %q, want right", boss.ZoneSide)
	}

	// 1. Drag boss all the way from RIGHT whitespace across to LEFT whitespace (~x=90, y=300)!
	rect, ok := tt.Find("小伙伴 拖拽体验")
	if !ok {
		t.Fatalf("boss button not found in accessibility tree")
	}
	startCX := rect.X + rect.W*0.5
	startCY := rect.Y + rect.H*0.5
	leftTargetX := float32(100)
	leftTargetY := float32(340)

	tt.Press(ui.Point{X: startCX, Y: startCY}, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: leftTargetX, Y: leftTargetY})
	tt.Frame()

	if !boss.Dragging {
		t.Fatalf("expected boss.Dragging=true mid-drag; rect=%+v boss=%+v", rect, *boss)
	}
	// Verify cute drag quip appears while carrying!
	hasDragQuip := false
	for _, q := range dragQuips {
		if tt.HasText(q) {
			hasDragQuip = true
			break
		}
	}
	if !hasDragQuip {
		t.Fatalf("expected drag quip while dragging, texts=%v", tt.Texts())
	}

	tt.Release(ui.Point{X: leftTargetX, Y: leftTargetY})
	tt.Frame()
	tt.Frame()

	if boss.Dragging {
		t.Fatalf("expected boss.Dragging=false after release")
	}
	if boss.PinnedSide != "left" || boss.ZoneSide != "left" {
		t.Fatalf("expected PinnedSide=left ZoneSide=left after dropping in left whitespace, got pinned=%q zone=%q x=%.1f",
			boss.PinnedSide, boss.ZoneSide, boss.X)
	}
	if boss.HomeReturnSec != 0 {
		t.Fatalf("expected HomeReturnSec=0 when dropped inside open left whitespace, got %.2f", boss.HomeReturnSec)
	}
	if stage.SelectedActorKey() != "" {
		t.Fatalf("drag release must NOT accidentally open mini-card, selected=%q", stage.SelectedActorKey())
	}
	hasLandQuip := false
	for _, q := range landQuips {
		if tt.HasText(q) {
			hasLandQuip = true
			break
		}
	}
	if !hasLandQuip {
		t.Fatalf("expected landing quip after drag drop, texts=%v", tt.Texts())
	}

	// 2. Now drag boss OVER the center chat reading column (x=900, y=420) -> sets HomeReturnSec = 5.5!
	rect2, ok := tt.Find("小伙伴 拖拽体验")
	if !ok {
		t.Fatalf("boss button not found on left side")
	}
	c2x := rect2.X + rect2.W*0.5
	c2y := rect2.Y + rect2.H*0.5
	chatDropX := float32(900)
	chatDropY := float32(420)

	tt.Press(ui.Point{X: c2x, Y: c2y}, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: chatDropX, Y: chatDropY})
	tt.Frame()
	tt.Release(ui.Point{X: chatDropX, Y: chatDropY})
	tt.Frame()
	tt.Frame()

	if math.Abs(boss.HomeReturnSec-5.5) > 0.05 {
		t.Fatalf("expected HomeReturnSec=5.5 when dropped over chat text, got %.2f (x=%.1f)", boss.HomeReturnSec, boss.X)
	}

	// 3. Unpause and step physics past 5.5s + walk-home time -> companion MUST return into open whitespace!
	geom := computeStageGeometry(1920, 960, 1280)
	t0 := time.Date(2026, 12, 28, 16, 0, 0, 0, time.UTC)
	roster := stage.buildRoster(props, t0)
	stage.lastStepAt = t0
	cur := t0
	for step := 0; step < 600; step++ { // ~19.8s total: 5.5s chill + ~14s walk back
		cur = cur.Add(33 * time.Millisecond)
		stage.stepRoamPhysics(roster, geom, cur, false)
	}
	if boss.HomeReturnSec != 0 {
		t.Fatalf("expected HomeReturnSec to reach 0, got %.2f", boss.HomeReturnSec)
	}
	_, boxW, boxH := actorFigureSize(roster[0].Variant, geom.H)
	rightZ, leftZ := computeWhitespaceZones(geom, boxW, boxH)
	returnedHome := isInsideZone(boss.X, boss.Y, rightZ, 12) || (leftZ != nil && isInsideZone(boss.X, boss.Y, *leftZ, 12))
	if !returnedHome {
		t.Fatalf("expected companion dropped over chat text to walk back to open whitespace, pos=(%.1f,%.1f) leftZ=%+v rightZ=%+v",
			boss.X, boss.Y, leftZ, rightZ)
	}
	assertCleanReactive(t, tt)
}

func TestCompanionStageInteractions(t *testing.T) {
	ui.TakeTurn(t)
	stage := NewCompanionStage()
	collapsedSig := ui.NewSignal(false)
	pausedSig := ui.NewSignal(false)
	skinsRev := ui.NewSignal(0)
	skins := map[string]string{}
	var pickedActor, pickedChar string
	var studioOpened, swarmOpened bool
	var jumpedAgent, jumpedSession string

	props := func(collapsed, paused bool) CompanionProps {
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
				collapsedSig.Set(next)
			},
			OnTogglePaused: func(next bool) {
				pausedSig.Set(next)
			},
			OnPickSkin: func(actorKey, charID string) {
				pickedActor, pickedChar = actorKey, charID
				skins[actorKey] = charID
				skinsRev.Set(skinsRev.Peek() + 1)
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

	tt := ui.NewTester(func() {
		c := ui.Current()
		pal := theme.For(false)
		c.SetTheme(theme.UITheme(false))
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(pal.CanvasBg)).Children(func() {
			ui.Dynamic(func() {
				_ = skinsRev.Get()
				stage.Render(pal, props(collapsedSig.Get(), pausedSig.Get()))
			})
		})
	}, 1440, 860)
	t.Cleanup(tt.Close)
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

	// Click 投喂 冰美式 -> drops floating treat badge & switches companion into happy celebration state!
	if err := tt.Click("投喂 冰美式"); err != nil {
		t.Fatalf("click 投喂 冰美式: %v", err)
	}
	tt.Frame()
	if !tt.HasText("开心ing") || stage.droppedTreat == nil {
		t.Fatalf("expected happy state pill & dropped treat after treat, dropped=%+v texts=%v", stage.droppedTreat, tt.Texts())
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
	if !pausedSig.Peek() {
		t.Fatalf("expected paused=true after clicking 暂停动效")
	}

	// Collapse stage -> compact Braun reopen pill ("小剧场") appears.
	if err := tt.Click("收起小剧场"); err != nil {
		t.Fatalf("click 收起小剧场: %v", err)
	}
	tt.Frame()
	if !collapsedSig.Peek() || !tt.HasText("小剧场") {
		t.Fatalf("expected collapsed reopen pill, collapsed=%v texts=%v", collapsedSig.Peek(), tt.Texts())
	}

	// Re-expand stage with 1 click!
	if err := tt.Click("展开工位小剧场"); err != nil {
		t.Fatalf("click 展开工位小剧场: %v", err)
	}
	tt.Frame()
	if collapsedSig.Peek() {
		t.Fatalf("expected stage re-expanded")
	}
	assertCleanReactive(t, tt)
}

func TestVisualAuditAll5CharactersSnapshot(t *testing.T) {
	ui.TakeTurn(t)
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

	tt := ui.NewTester(func() {
		c := ui.Current()
		pal := theme.For(false)
		c.SetTheme(theme.UITheme(false))
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(18, 22), style.Gap(12), style.Background(pal.CanvasBg)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10)).Children(func() {
				ui.Text("Astrorder MyGo · Live2D 全 5 角色原生 GPU 骨骼渲染走查").
					Style(style.FontSize(16), style.FontWeight(750), style.TextColor(pal.Ink))
				ui.Box().Style(style.Grow(1))
				ui.Text("stella · kuro · sora · mochi · stella_classic").
					Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Muted))
			})

			// Column headers
			ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Padding(0, 0, 0, 126)).Children(func() {
				for _, cid := range AllCharacters {
					sp := SpecFor(cid)
					ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Gap(2)).Children(func() {
						ui.Text(sp.Label).Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(pal.Ink), style.SingleLine(true))
						ui.Text(string(cid)).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Muted), style.SingleLine(true))
					})
				}
			})

			// 4 state rows x 5 characters
			for _, st := range states {
				st := st
				ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center)).Children(func() {
					ui.Box().Style(style.Width(114), style.NoShrink(true)).Children(func() {
						ui.Text(st.Label).Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(pal.Muted), style.SingleLine(true))
					})
					for _, cid := range AllCharacters {
						cid := cid
						ui.Box().
							Style(style.Grow(1), style.Height(148), style.Radius(14), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Justify(style.Center)).
							Children(func() {
								RenderRig(RigOptions{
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
			ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center)).Children(func() {
				ui.Box().Style(style.Width(114), style.NoShrink(true)).Children(func() {
					ui.Text("bust · 头像特写").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(pal.Orange), style.SingleLine(true))
				})
				for _, cid := range AllCharacters {
					cid := cid
					ui.Row().
						Style(style.Grow(1), style.Height(78), style.Padding(8, 12), style.Gap(10), style.Align(style.Center), style.Justify(style.Center), style.Radius(14), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
						Children(func() {
							ui.Box().Style(style.Width(60), style.Height(60), style.Radius(12), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.BorderStrong), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
								RenderRig(RigOptions{
									Key:       "audit-bust-" + string(cid),
									ActorKey:  "bust:" + string(cid),
									Character: cid,
									State:     StateIdle,
									Framing:   FramingBust,
									Size:      58,
									FixedNow:  fixed,
								})
							})
							ui.Text(SpecFor(cid).ShortLabel).Style(style.FontSize(12), style.FontWeight(700), style.TextColor(pal.Ink), style.SingleLine(true))
						})
				}
			})
		})
	}, 1160, 820)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	outPath := resolveLive2DSnapshotPath(t, "audit_live2d_all5.png")
	savePNG(t, outPath, tt)
	assertCleanReactive(t, tt)
}

func TestVisualAuditCompanionStageSnapshot(t *testing.T) {
	ui.TakeTurn(t)
	fixed := time.Date(2026, 12, 28, 14, 30, 1, 200_000_000, time.UTC)
	stage := NewCompanionStage()
	skins := map[string]string{}

	props := CompanionProps{
		Session: api.Session{
			ID:            "sess-main",
			AgentID:       "agy-wsl",
			Title:         "星序原生 Live2D 自由漫游工位",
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
			{ID: "tk-2", SessionID: "sess-main", AgentID: "agy-wsl", Kind: "subagent", Title: "文档审查复盘", Status: "running"},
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
		AvailW:           1800,
		AvailH:           920,
		ReadingW:         1120,
		Skins:            skins,
		OnPickSkin:       func(k, v string) { skins[k] = v },
		OnOpenStudio:     func() {},
		OnOpenSession:    func(a, s string) {},
		OnOpenSwarmPanel: func() {},
		FixedNow:         fixed,
	}

	// Pre-open the floating Braun mini-card on the main boss companion for visual verification.
	stage.SelectActor("session:agy-wsl::sess-main")

	tt := ui.NewTester(func() {
		c := ui.Current()
		pal := theme.For(false)
		c.SetTheme(theme.UITheme(false))
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(pal.CanvasBg)).Children(func() {
			// Simulated Wide Chat View layout (60px header + centered 1120px reading stream + bottom composer)
			// Leaving open 340px whitespace margins on BOTH left and right for roaming companions!
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				// 60px top header
				ui.Row().Style(style.Width(style.Fill), style.Height(60), style.Padding(0, 24), style.Align(style.Center), style.Gap(10), style.Background(pal.SidebarBg), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						theme.StatusDot(pal.Orange, 8)
						ui.Text("星序原生 Live2D 自由漫游工位").Style(style.FontSize(15), style.FontWeight(700), style.TextColor(pal.Ink))
						ui.Text("Antigravity · gemini-neon-xhigh · 左右两侧自由留白漫游").Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Muted))
					})

				// Centered 1120px chat reading stream
				ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Padding(24, 24), style.Gap(16)).Children(func() {
					ui.Column().Style(style.Width(1120), style.Gap(14)).Children(func() {
						ui.Box().Style(style.Padding(14, 18), style.Radius(14), style.Background(pal.UserBubbleBg), style.BorderWidth(1), style.BorderColor(pal.UserBubbleBorder)).Children(func() {
							ui.Text("把聊天页 Live2D 工位小剧场升级为左右两侧全留白自由漫游 + 真实拖拽拎起来玩，同时彻底清理历史子会话与 coordinator 重复幽灵。").
								Style(style.FontSize(14), style.TextColor(pal.Ink))
						})
						ui.Column().Style(style.Padding(16, 18), style.Radius(14), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Gap(8)).Children(func() {
							ui.Text("已完成全留白自主漫游引擎、原生拖拽交互与幽灵过滤升级！").
								Style(style.FontSize(14.5), style.FontWeight(650), style.TextColor(pal.Ink))
							ui.Text("• 宽屏下自动利用左右两侧开放留白区域均衡分布小精灵，多轮 AABB 碰撞避让确保零重叠、零遮挡正文。\n• 支持左键按住拖拽任意小精灵跨左右区摆放（拎起悬空摇晃 + 松手安全着陆），拖到正文区 5.5 秒后自动悠闲走回留白区。\n• 严格过滤其他会话的临时子代理（@research/@self/@swarm/[侧边聊天]）、超 24h 僵尸任务与重复的 coordinator。").
								Style(style.FontSize(13), style.TextColor(pal.Muted))
						})
					})
				})

				// Bottom composer bar
				ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center), style.Padding(0, 24, 18, 24), style.NoShrink(true)).Children(func() {
					ui.Box().Style(style.Width(1120), style.Height(112), style.Padding(14, 16), style.Radius(16), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.BorderStrong)).Children(func() {
						ui.Text("向 Antigravity 发送指令…（左右两侧留白区小精灵自由散步，右下角独立悬浮微控胶囊）").
							Style(style.FontSize(13), style.TextColor(pal.Subtle))
					})
				})
			})

			// Mount the free-roaming Live2D Companion Stage across BOTH left & right whitespace!
			stage.Render(pal, props)
		})
	}, 1800, 920)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	if !tt.HasText("切换 Live2D 形象") || !tt.HasText("投喂加餐") || !tt.HasText("进入工位大厅") {
		t.Fatalf("companion stage audit snapshot missing mini-card content, texts=%v", tt.Texts())
	}

	outPath := resolveLive2DSnapshotPath(t, "audit_live2d_companion_stage.png")
	savePNG(t, outPath, tt)
	assertCleanReactive(t, tt)
}
