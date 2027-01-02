package shareinbox_test

import (
	"context"
	"encoding/json"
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
	"astrorder.dev/mygo/internal/features/shareinbox"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func TestShareInboxModalReceiveRouteAndIngest(t *testing.T) {
	ui.TakeTurn(t)
	var (
		mu              sync.Mutex
		promotedFiles   []string
		sentText        string
		sentAttIDs      []string
		dismissStatus   string
		dismissTarget   string
		ingestedFile    string
		ingestedSource  string
		createdTodoText string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/share-inbox":
			_ = json.NewEncoder(w).Encode(api.ShareInboxListResponse{
				OK:           true,
				PendingCount: 1,
				Notice: &api.ShareInboxNotice{
					ID:       "ntc-wechat-1",
					Title:    "微信转发组件自愈完成",
					Message:  "已清理卡死的微信转发进程，下次转发将直接送达",
					Repaired: true,
				},
				Items: []api.ShareInboxItem{
					{
						ID:            "sh-wechat-1",
						SourceApp:     "微信",
						Title:         "Win32 TransferTarget Sample",
						ExtractedText: "2026-12-29 09:14:59\n请查收本次运维评估材料",
						Files: []api.ShareInboxFile{
							{ID: "f-zip", Name: "wechat_chat.zip", Size: 8192},
							{ID: "f-pdf", Name: "评估报告.pdf", Size: 4096, FromArchive: true},
						},
						Status: "pending",
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/overview":
			_ = json.NewEncoder(w).Encode(api.NoosphereOverview{
				OK: true,
				Realms: []api.NoosphereRealm{
					{ID: "realm_work", Name: "工作"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/concierge/state":
			_ = json.NewEncoder(w).Encode(api.ConciergeLiveState{
				ActiveRealmID:    "realm_work",
				RealmSessionKeys: map[string]string{"realm_work": "ag-agy::sess-work"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/share-inbox/sh-wechat-1/promote-attachments":
			var body struct {
				FileIDs []string `json:"file_ids"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			promotedFiles = append([]string(nil), body.FileIDs...)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"attachments": []api.Attachment{
					{ID: "att-pdf-1", Name: "评估报告.pdf", MediaType: "application/pdf", Size: 4096},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/commands":
			var body api.CommandPayload
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			sentText = body.Text
			sentAttIDs = append([]string(nil), body.AttachmentIDs...)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.Command{ID: "cmd-1", State: "done"})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/dismiss"):
			var body struct {
				Status       string `json:"status"`
				RoutedTarget string `json:"routed_target"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			dismissStatus = body.Status
			dismissTarget = body.RoutedTarget
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/todos":
			var td api.OfficeTodoItem
			_ = json.NewDecoder(r.Body).Decode(&td)
			mu.Lock()
			createdTodoText = td.Text
			mu.Unlock()
			td.ID = "todo-1"
			_ = json.NewEncoder(w).Encode(td)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/share-inbox/ingest":
			if err := r.ParseMultipartForm(4 << 20); err == nil && r.MultipartForm != nil {
				fhs := r.MultipartForm.File["files"]
				mu.Lock()
				ingestedSource = r.FormValue("source_app")
				if len(fhs) > 0 {
					ingestedFile = fhs[0].Filename
				}
				mu.Unlock()
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"item": api.ShareInboxItem{
					ID:        "sh-ios-1",
					SourceApp: "iOS 外部应用",
					Title:     "receipt.pdf",
					Status:    "pending",
				},
			})
		default:
			http.Error(w, "unhandled: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Sessions[api.ScopeKey("ag-agy", "sess-1")] = api.Session{
			ID: "sess-1", AgentID: "ag-agy", Title: "研发主会话", UpdatedAt: "2026-12-29T09:00:00Z",
		}
	})

	var opened [2]string
	modal := shareinbox.NewModal(st, client, shareinbox.Callbacks{
		OnOpenSession: func(aid, sid string) {
			mu.Lock()
			opened = [2]string{aid, sid}
			mu.Unlock()
		},
	})

	// 1. LoadPending pulls WeChat item + self-heal notice
	modal.LoadPending(true)
	deadline := time.Now().Add(3 * time.Second)
	for !modal.IsOpen() && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	if !modal.IsOpen() {
		t.Fatalf("expected ShareInboxModal to open after LoadPending")
	}

	// Verify notice toast was pushed
	var toastCount int
	st.Read(func(s *state.State) { toastCount = len(s.Toasts) })
	if toastCount == 0 {
		t.Fatalf("expected WeChat self-heal notice toast to be pushed")
	}

	// 2. Render modal and send immediately to selected existing session
	tt := ui.NewTester(func() {
		c := ui.Current()
		st.BindUIContext(c)
		theme.BindWindowTheme(c, st.DarkSig())
		pal := theme.For(false)
		modal.View(pal, false)
	}, 900, 800)
	t.Cleanup(tt.Close)
	tt.Frame()

	if !tt.HasText("收到外部转发") || !tt.HasText("微信") || !tt.HasText("评估报告.pdf") {
		t.Fatalf("expected modal header & extracted file chip; texts=%v", tt.Texts())
	}
	if err := tt.Click("立即发送"); err != nil {
		t.Fatalf("click 立即发送: %v", err)
	}

	deadline = time.Now().Add(3 * time.Second)
	for modal.IsOpen() && time.Now().Before(deadline) {
		tt.Frame()
		time.Sleep(15 * time.Millisecond)
	}
	tt.Frame()
	if modal.IsOpen() {
		t.Fatalf("expected modal to close after routing the only pending item")
	}

	mu.Lock()
	gotPromoted := append([]string(nil), promotedFiles...)
	gotText := sentText
	gotAtts := append([]string(nil), sentAttIDs...)
	gotDismissStatus := dismissStatus
	gotDismissTarget := dismissTarget
	gotOpened := opened
	mu.Unlock()

	// Smart file selection must pick extracted f-pdf over wrapper f-zip!
	if len(gotPromoted) != 1 || gotPromoted[0] != "f-pdf" {
		t.Fatalf("expected only extracted file f-pdf promoted, got %v", gotPromoted)
	}
	if !strings.Contains(gotText, "来自 微信 的转发") || !strings.Contains(gotText, "请查收本次运维评估材料") {
		t.Fatalf("unexpected sent text: %q", gotText)
	}
	if len(gotAtts) != 1 || gotAtts[0] != "att-pdf-1" {
		t.Fatalf("unexpected sent attachment IDs: %v", gotAtts)
	}
	if gotDismissStatus != "routed" || !strings.Contains(gotDismissTarget, "sess-1") {
		t.Fatalf("expected routed dismiss, got status=%q target=%q", gotDismissStatus, gotDismissTarget)
	}
	if gotOpened[0] != "ag-agy" || gotOpened[1] != "sess-1" {
		t.Fatalf("expected OnOpenSession(ag-agy, sess-1), got %v", gotOpened)
	}

	// 3. Realtime WebSocket share_inbox.received event opens modal immediately + route to Todo
	wsData, _ := json.Marshal(map[string]any{
		"item": map[string]any{
			"id":         "sh-ws-2",
			"source_app": "微信",
			"text":       "下周一提交安全整改复测报告",
			"status":     "pending",
		},
	})
	handled := modal.HandleEvent(api.EventEnvelope{
		Type: "share_inbox.received",
		Data: wsData,
	})
	if !handled || !modal.IsOpen() {
		t.Fatalf("expected share_inbox.received WS event to open modal")
	}
	tt.Frame()
	if err := tt.Click("加入个人待办"); err != nil {
		t.Fatalf("click 加入个人待办 tab: %v", err)
	}
	if err := tt.Click("加入待办"); err != nil {
		t.Fatalf("click 加入待办 submit: %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for modal.IsOpen() && time.Now().Before(deadline) {
		tt.Frame()
		time.Sleep(15 * time.Millisecond)
	}
	tt.Frame()
	mu.Lock()
	gotTodo := createdTodoText
	mu.Unlock()
	if gotTodo != "下周一提交安全整改复测报告" {
		t.Fatalf("expected created todo text, got %q", gotTodo)
	}

	// 4. iOS staged file ingestion strips 8-hex prefix and opens modal
	tmpDir := filepath.Join(t.TempDir(), "astrorder-incoming-share")
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(tmpDir, "a1b2c3d4-receipt.pdf")
	if err := os.WriteFile(staged, []byte("%PDF-1.4 test"), 0o644); err != nil {
		t.Fatal(err)
	}
	modal.IngestFile(context.Background(), "iOS 外部应用", staged)
	deadline = time.Now().Add(3 * time.Second)
	for !modal.IsOpen() && time.Now().Before(deadline) {
		tt.Frame()
		time.Sleep(15 * time.Millisecond)
	}
	tt.Frame()
	if !modal.IsOpen() {
		t.Fatalf("expected modal to open after iOS IngestFile")
	}
	mu.Lock()
	gotFile := ingestedFile
	gotSrc := ingestedSource
	mu.Unlock()
	if gotFile != "receipt.pdf" || gotSrc != "iOS 外部应用" {
		t.Fatalf("expected stripped filename receipt.pdf and source iOS 外部应用, got file=%q src=%q", gotFile, gotSrc)
	}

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
