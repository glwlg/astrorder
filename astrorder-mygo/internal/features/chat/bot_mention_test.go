package chat

import (
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func TestChatComposerBotMentionPickerLazyFetchAndSendExpansion(t *testing.T) {
	ui.TakeTurn(t)
	var (
		mu          sync.Mutex
		botsHits    int
		filesHits   int
		sentText    string
		sentSession string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/bots":
			mu.Lock()
			botsHits++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.BotSummary{
					{ID: "bot-1", Slug: "code-reviewer", Name: "代码审查官", Description: "负责架构与安全代码审查"},
					{ID: "bot-2", Slug: "qa-bot", Name: "自动化测试专员", Description: "执行回归测试并输出报告"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/files/search":
			mu.Lock()
			filesHits++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"root": "/ws/demo",
				"items": []api.FileTreeEntry{
					{Name: "composer.go", Path: "internal/features/chat/composer.go", IsDir: false},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/commands":
			var req api.CommandPayload
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			sentText = req.Text
			sentSession = req.SessionID
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.Command{
				ID:        "cmd-sent-1",
				AgentID:   req.AgentID,
				SessionID: req.SessionID,
				Action:    req.Action,
				State:     "accepted",
				Text:      req.Text,
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		}
	}))
	defer srv.Close()

	st, _ := makeSeededStore()
	// Start with empty st.Bots so we verify lazy ListBots fetch on typing "@"!
	st.Update(func(s *state.State) {
		s.Bots = nil
		s.Sidecar.FileTree = api.FileTree{}
	})

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	v := New(st, client, Callbacks{})
	render := func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
	tt := ui.NewTester(render, 1280, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. User types "@" -> lazy fetches Bots & workspace files, renders @Bot:* right at the top!
	v.inputSig.Set("@")
	tt.Frame()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("@Bot:code-reviewer") && tt.HasText("@Bot:qa-bot") && tt.HasText("@composer.go") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	for _, want := range []string{"提及与文件 · @", "@Bot:code-reviewer", "代码审查官", "@Bot:qa-bot", "Bot", "@黑板", "@浏览器", "@群星", "@composer.go"} {
		if !tt.HasText(want) {
			t.Fatalf("@ mention popup missing %q; texts=%v", want, tt.Texts())
		}
	}

	// Capture visual audit snapshot of the Braun @ mention popup with Specialist Bots!
	snapDir := "/home/luwei/.gemini/antigravity-cli/brain/3585f94c-84bd-49ef-8cab-8ae9a602189d/snapshots"
	if err := os.MkdirAll(snapDir, 0o755); err == nil {
		if f, err := os.Create(filepath.Join(snapDir, "audit_chat_bot_mention_picker.png")); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}

	// 2. CJK-adjacent "@bot" filters straight to Specialist Bots and inserts "@Bot:code-reviewer " on click!
	v.inputSig.Set("请帮我叫@bot")
	tt.Frame()
	if !tt.HasText("@Bot:code-reviewer") || !tt.HasText("@Bot:qa-bot") || tt.HasText("@黑板") {
		t.Fatalf("expected CJK-adjacent @bot to filter to Bots only; texts=%v", tt.Texts())
	}
	if err := tt.Click("@Bot:code-reviewer"); err != nil {
		t.Fatalf("click @Bot:code-reviewer row: %v", err)
	}
	tt.Frame()

	var curInput string
	st.Read(func(s *state.State) { curInput = s.Composer.Input })
	if curInput != "请帮我叫@Bot:code-reviewer " {
		t.Fatalf("composer input after clicking @Bot:code-reviewer = %q, want %q", curInput, "请帮我叫@Bot:code-reviewer ")
	}

	// 3. Submit composer -> expands @Bot:code-reviewer into real aoa bots invoke directive!
	v.inputSig.Set("请帮我叫@Bot:code-reviewer 审查当前改动")
	tt.Frame()
	v.submitComposer(false)

	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		got := sentText
		mu.Unlock()
		if got != "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	mu.Lock()
	gotText := sentText
	gotSess := sentSession
	bHits := botsHits
	fHits := filesHits
	mu.Unlock()

	if bHits == 0 || fHits == 0 {
		t.Fatalf("expected lazy ListBots (%d) and SearchFiles (%d) calls", bHits, fHits)
	}
	if gotSess == "" {
		t.Fatalf("expected POST /api/v1/messages dispatched")
	}
	for _, want := range []string{
		"【星序 · Bot 派单指令（目标 Bot：code-reviewer）】",
		"aoa bots invoke --bot code-reviewer",
		"请帮我叫@Bot:code-reviewer 审查当前改动",
	} {
		if !strings.Contains(gotText, want) {
			t.Fatalf("sent message missing expanded bot directive %q:\n%s", want, gotText)
		}
	}
}
