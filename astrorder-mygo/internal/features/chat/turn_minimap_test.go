package chat

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/theme"
)

func TestCleanMinimapSnippet(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"plain", "帮我重构一下收件箱页面", "帮我重构一下收件箱页面"},
		{"code fence", "看看这段代码\n```go\nfmt.Println(1)\n```\n有没有问题", "看看这段代码 [代码片段] 有没有问题"},
		{"markdown markers", "## > **重要** `foo`", "重要 foo"},
		{"empty attachment fallback", "   \n\t  ", "附件消息"},
		{"long truncation", strings.Repeat("星", 80), strings.Repeat("星", 64) + "…"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cleanMinimapSnippet(tc.in); got != tc.want {
				t.Fatalf("cleanMinimapSnippet(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestTurnMinimapStrideCapPreservesFirstAndLast(t *testing.T) {
	st, sess := makeSeededStore()
	msgs := make([]api.Message, 0, 120)
	base := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
	for i := 1; i <= 60; i++ {
		msgs = append(msgs,
			api.Message{
				ID:        fmt.Sprintf("u-%d", i),
				Role:      "user",
				Text:      fmt.Sprintf("第 %d 轮提问内容", i),
				CreatedAt: base.Add(time.Duration(i*2) * time.Minute).Format(time.RFC3339),
			},
			api.Message{
				ID:        fmt.Sprintf("a-%d", i),
				Role:      "assistant",
				Text:      fmt.Sprintf("第 %d 轮助手回复", i),
				CreatedAt: base.Add(time.Duration(i*2+1) * time.Minute).Format(time.RFC3339),
			},
		)
	}
	st.SetMessages(sess.AgentID, sess.ID, msgs, "")
	v := New(st, nil, Callbacks{})
	snap := v.snapshot()
	rows := v.buildStreamRows(&snap)
	nodes := buildTurnMinimapNodes(&snap, rows, v)
	if len(nodes) > turnMinimapMaxNodes+2 {
		t.Fatalf("expected stride-capped nodes <= %d, got %d", turnMinimapMaxNodes+2, len(nodes))
	}
	if nodes[0].ID != "u-1" || nodes[0].TurnIndex != 1 {
		t.Fatalf("expected first node u-1 (#1), got %+v", nodes[0])
	}
	last := nodes[len(nodes)-1]
	if last.ID != "u-60" || last.TurnIndex != 60 {
		t.Fatalf("expected last node u-60 (#60), got %+v", last)
	}
}

func TestTurnMinimapRenderHoverJumpAndResponsiveHide(t *testing.T) {
	ui.TakeTurn(t)
	st, sess := makeSeededStore()
	base := time.Date(2026, 12, 31, 10, 0, 0, 0, time.Local)
	longReply := strings.Repeat("这是一段较长的架构分析与实现细节说明，用于撑开消息流高度以验证右侧快速跳转条滚动定位准确性。\n\n", 8)

	var msgs []api.Message
	prompts := []string{
		"检查行动收件箱为什么默认展示已完成待办",
		"补齐会议行动项与巡检异常置顶提醒",
		"排查会话顶栏 99 个运行中会话计数异常",
		"恢复会话窗口右侧的消息快速跳转条",
		"运行全量竞态测试并导出视觉走查截图",
	}
	for i, prompt := range prompts {
		msgs = append(msgs,
			api.Message{
				ID:        fmt.Sprintf("u-%d", i+1),
				Role:      "user",
				Text:      prompt,
				CreatedAt: base.Add(time.Duration(i*5) * time.Minute).Format(time.RFC3339),
			},
			api.Message{
				ID:        fmt.Sprintf("a-%d", i+1),
				Role:      "assistant",
				Text:      fmt.Sprintf("针对「%s」的处理说明：\n\n%s", prompt, longReply),
				CreatedAt: base.Add(time.Duration(i*5+1) * time.Minute).Format(time.RFC3339),
			},
		)
	}
	st.SetMessages(sess.AgentID, sess.ID, msgs, "")

	v := New(st, nil, Callbacks{})
	fixedNow := base.Add(30 * time.Minute)
	tt := ui.NewTesterWith(func() {
		v.Render()
	}, 1280, 820, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	// Verify right-side quick-jump ticks exist for user turns.
	firstTickLbl := "我的消息 · #1：检查行动收件箱为什么默认展示已完成待办"
	lastTickLbl := "我的消息 · #5：运行全量竞态测试并导出视觉走查截图"
	firstRect, ok := tt.Find(firstTickLbl)
	if !ok {
		t.Fatalf("expected minimap tick %q to be rendered; labels=%v", firstTickLbl, tt.Texts())
	}
	if _, ok := tt.Find(lastTickLbl); !ok {
		t.Fatalf("expected last minimap tick %q to be rendered", lastTickLbl)
	}
	if firstRect.X < 1200 {
		t.Fatalf("expected minimap tick near right edge (x>=1200), got %+v", firstRect)
	}

	// Hover first tick -> floating preview tooltip must appear on the left of the rail.
	tt.MoveTo(ui.Point{X: firstRect.X + firstRect.W/2, Y: firstRect.Y + firstRect.H/2})
	tt.Frame()
	if !tt.HasText("我的消息 · #1") || !tt.HasText("检查行动收件箱为什么默认展示已完成待办") {
		t.Fatalf("expected hover preview tooltip for #1; texts=%v", tt.Texts())
	}

	if dir := os.Getenv("ASTRORDER_AUDIT_DIR"); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
		saveTestPNG(t, tt, filepath.Join(dir, "audit_chat_turn_minimap_light.png"))
		st.SetDark(true)
		tt.Frame()
		tt.MoveTo(ui.Point{X: firstRect.X + firstRect.W/2, Y: firstRect.Y + firstRect.H/2})
		tt.Frame()
		saveTestPNG(t, tt, filepath.Join(dir, "audit_chat_turn_minimap_dark.png"))
		st.SetDark(false)
		tt.Frame()
	}

	bottomY := v.listScrollState.Y()
	if v.listScrollState.MaxY() <= 100 || bottomY < v.listScrollState.MaxY()-10 {
		t.Fatalf("expected scrollable chat starting near bottom, got Y=%.1f MaxY=%.1f", bottomY, v.listScrollState.MaxY())
	}

	// Click first tick -> scrolls transcript up to first user message & activates highlight!
	if err := tt.Click(firstTickLbl); err != nil {
		t.Fatalf("click first minimap tick: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if v.listScrollState.Y() >= bottomY-50 {
		t.Fatalf("expected minimap click to scroll up toward message #1, before=%.1f after=%.1f", bottomY, v.listScrollState.Y())
	}
	if v.minimapActiveID != "u-1" {
		t.Fatalf("expected minimapActiveID=u-1 after jump, got %q", v.minimapActiveID)
	}
	if v.minimapHighlightID != "u-1" {
		t.Fatalf("expected minimapHighlightID=u-1 after jump, got %q", v.minimapHighlightID)
	}

	// Verify narrow viewport (<720px) hides the minimap (matching turnMinimap.css).
	ttNarrow := ui.NewTesterWith(func() {
		v.Render()
	}, 640, 800, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(ttNarrow.Close)
	ttNarrow.Frame()
	if _, ok := ttNarrow.Find(firstTickLbl); ok {
		t.Fatalf("expected minimap to hide on narrow viewport (<720px)")
	}

	// Verify single-user-message thread hides the minimap (matching TurnMinimap.tsx:137).
	stSingle, sessSingle := makeSeededStore()
	stSingle.SetMessages(sessSingle.AgentID, sessSingle.ID, msgs[:2], "")
	vSingle := New(stSingle, nil, Callbacks{})
	ttSingle := ui.NewTesterWith(func() {
		p := theme.For(false)
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.CanvasBg)).Children(func() {
			vSingle.Render()
		})
	}, 1280, 820, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(ttSingle.Close)
	ttSingle.Frame()
	if _, ok := ttSingle.Find(firstTickLbl); ok {
		t.Fatalf("expected minimap to hide when fewer than 2 user messages exist")
	}
}

func saveTestPNG(t *testing.T, tt *ui.Tester, path string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatalf("encode %s: %v", path, err)
	}
}
