package chat

import (
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func TestDetectQuickConfirmParityCases(t *testing.T) {
	// 1. Exact deploy confirmation prompt from Screenshot 2 (with trailing Run /swarm board hint).
	deployPrompt := `### 验证与产物
- 正式打包版 astrorder-mygo/dist/Astrorder.exe 已重编就绪。

请确认当前无进行中的会议录音，回复确认后我立即执行 ` + "`node scripts/deploy-local.mjs --desktop`" + ` 更新运行中的 P:\DevApp\Astrorder\Astrorder.exe。

Run /swarm board (default shortcut alt+s) to open the live board.`

	got := DetectQuickConfirm(deployPrompt)
	if got == nil {
		t.Fatal("expected QuickConfirm suggestion for deploy confirmation prompt, got nil")
	}
	if got.Kind != QuickConfirmDeploy || got.ButtonLabel != "确认发布部署" || got.ReplyText != "确认，请执行发布部署。" || got.Tone != "caution" {
		t.Fatalf("unexpected deploy suggestion: %+v", got)
	}

	// 2. Commit & push prompt.
	cp := DetectQuickConfirm("代码和测试都已通过，确认现在提交并推送到 origin/master 吗？")
	if cp == nil || cp.Kind != QuickConfirmCommitPush || cp.ButtonLabel != "确认提交并推送" {
		t.Fatalf("expected commit_push suggestion, got %+v", cp)
	}

	// 3. Plan execution prompt.
	ex := DetectQuickConfirm("以上方案没问题的话，我立即修改代码并补齐测试。")
	if ex == nil || ex.Kind != QuickConfirmExecute || ex.ReplyText != "确认，请按上述方案执行。" {
		t.Fatalf("expected execute suggestion, got %+v", ex)
	}

	// 4. Generic continue confirmation.
	gn := DetectQuickConfirm("请确认是否继续？")
	if gn == nil || gn.Kind != QuickConfirmGeneric || gn.ReplyText != "确认，请继续。" {
		t.Fatalf("expected generic confirm suggestion, got %+v", gn)
	}

	// 5. Past tense / no confirmation needed MUST return nil.
	if got := DetectQuickConfirm("已完成发布部署，无需再次确认。"); got != nil {
		t.Fatalf("expected nil for already-completed statement, got %+v", got)
	}

	// 6. Open multiple-choice question MUST return nil.
	if got := DetectQuickConfirm("请问你更倾向于哪种方案：选择 A 还是 B？"); got != nil {
		t.Fatalf("expected nil for open choice question, got %+v", got)
	}
}

func TestChatLoadingSkeletonPreventsEmptyWelcomeFlash(t *testing.T) {
	ui.TakeTurn(t)
	st := state.NewStore()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	client := api.NewClient(api.Config{BaseURL: srv.URL, Token: "tok"})

	st.Update(func(s *state.State) {
		s.Connected = true
		s.Sessions[api.ScopeKey("agy", "s-stock")] = api.Session{
			ID:      "s-stock",
			AgentID: "agy",
			Title:   "Stock开发",
			Status:  "idle",
		}
	})
	st.SetActiveSession("agy", "s-stock")
	st.SetMessagesLoading("agy", "s-stock", true)

	v := New(st, client, Callbacks{})
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
	}, 1100, 760)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	snapDir := "/home/luwei/.gemini/antigravity-cli/brain/3585f94c-84bd-49ef-8cab-8ae9a602189d/snapshots"
	if err := os.MkdirAll(snapDir, 0o755); err == nil {
		if f, err := os.Create(filepath.Join(snapDir, "audit_loading_skeleton.png")); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}

	// While loading, MUST show loading skeleton and MUST NOT flash empty welcome starter buttons!
	if !tt.HasText("正在加载「Stock开发」的对话记录…") {
		t.Fatalf("expected loading skeleton text while MessagesLoading=true, texts=%v", tt.Texts())
	}
	if tt.HasText("启动 /swarm 协同") || tt.HasText("先制定 /plan 方案") {
		t.Fatalf("empty-session welcome buttons MUST NOT flash while messages are loading, texts=%v", tt.Texts())
	}

	// Once SetMessages lands with empty slice, empty welcome state MAY appear.
	st.SetMessages("agy", "s-stock", nil, "")
	tt.Frame()
	tt.Frame()
	if tt.HasText("正在加载「Stock开发」的对话记录…") {
		t.Fatalf("expected loading skeleton gone after SetMessages")
	}
	if !tt.HasText("启动 /swarm 协同") {
		t.Fatalf("expected empty-session welcome state once confirmed empty, texts=%v", tt.Texts())
	}
}

func TestQuickConfirmBarRenderFillAndSend(t *testing.T) {
	ui.TakeTurn(t)
	var sentText atomic.Value
	var sentID atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/services/jev/quick-confirm":
			_, _ = w.Write([]byte(`{"configured":false,"source":"unconfigured","needs_confirm":false}`))
		case "/api/v1/commands":
			var body api.CommandPayload
			_ = json.NewDecoder(r.Body).Decode(&body)
			sentID.Store(body.ID)
			sentText.Store(body.Text)
			_ = json.NewEncoder(w).Encode(api.Command{
				ID:        body.ID,
				AgentID:   body.AgentID,
				SessionID: body.SessionID,
				Action:    "send",
				State:     "accepted",
				Text:      body.Text,
				TargetID:  "m-asst-deploy",
			})
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	client := api.NewClient(api.Config{BaseURL: srv.URL, Token: "tok"})
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Sessions[api.ScopeKey("agy", "s1")] = api.Session{
			ID:      "s1",
			AgentID: "agy",
			Title:   "功能迭代",
			Status:  "idle",
		}
	})
	st.SetActiveSession("agy", "s1")
	st.SetMessages("agy", "s1", []api.Message{
		{
			ID:        "m-asst-deploy",
			AgentID:   "agy",
			SessionID: "s1",
			Role:      "assistant",
			Kind:      "message",
			Text:      "请确认当前无进行中的会议录音，回复确认后我立即执行 `node scripts/deploy-local.mjs --desktop` 更新运行中的 Astrorder.exe。",
			CreatedAt: time.Now().UTC().Format(time.RFC3339),
		},
	}, "")

	v := New(st, client, Callbacks{})
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
	}, 1100, 760)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	snapDir := "/home/luwei/.gemini/antigravity-cli/brain/3585f94c-84bd-49ef-8cab-8ae9a602189d/snapshots"
	if err := os.MkdirAll(snapDir, 0o755); err == nil {
		if f, err := os.Create(filepath.Join(snapDir, "audit_quick_confirm_bar.png")); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}

	if !tt.HasText("待确认") || !tt.HasText("确认发布部署") || !tt.HasText("修改后发") {
		t.Fatalf("expected QuickConfirmBar rendered below assistant reply, texts=%v", tt.Texts())
	}

	// 1. Clicking "修改后发" populates composer input.
	if err := tt.Click("修改后发"); err != nil {
		t.Fatalf("click 修改后发: %v", err)
	}
	tt.Frame()
	var draft string
	st.Read(func(s *state.State) { draft = s.Composer.Input })
	if draft != "确认，请执行发布部署。" {
		t.Fatalf("composer input after 修改后发 = %q, want %q", draft, "确认，请执行发布部署。")
	}

	// 2. Clicking "确认发布部署" sends idempotent quick-confirm command and transitions to "已确认".
	if err := tt.Click("确认发布部署"); err != nil {
		t.Fatalf("click 确认发布部署: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("已确认") && strings.Contains(strings.Join(tt.Texts(), " "), "已发送「确认，请执行发布部署。」") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !tt.HasText("已确认") {
		t.Fatalf("expected QuickConfirmBar settled to 已确认, texts=%v", tt.Texts())
	}
	if gotID, _ := sentID.Load().(string); gotID != "quick-confirm:m-asst-deploy" {
		t.Fatalf("sent command id = %q, want quick-confirm:m-asst-deploy", gotID)
	}
	if gotTxt, _ := sentText.Load().(string); gotTxt != "确认，请执行发布部署。" {
		t.Fatalf("sent command text = %q, want 确认，请执行发布部署。", gotTxt)
	}
}
