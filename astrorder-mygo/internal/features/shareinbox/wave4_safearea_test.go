package shareinbox_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/shareinbox"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func TestShareInboxModalSafeAreaAndKeyboardAdaptiveLayout(t *testing.T) {
	ui.TakeTurn(t)
	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Sessions[api.ScopeKey("ag-agy", "sess-1")] = api.Session{
			ID: "sess-1", AgentID: "ag-agy", Title: "移动端主会话",
		}
	})

	modal := shareinbox.NewModal(st, nil, shareinbox.Callbacks{})
	modal.EnqueueItem(api.ShareInboxItem{
		ID:        "sh-ios-safe-1",
		SourceApp: "微信",
		Title:     "移动端安全区测试转发",
		Text:      "这是一段来自微信的分享文本，测试在灵动岛、窄屏及软键盘弹起时的弹窗高度与底部提交栏可见性。",
		Status:    "pending",
	})

	tt := ui.NewTester(func() {
		c := ui.Current()
		st.BindUIContext(c)
		theme.BindWindowTheme(c, st.DarkSig())
		modal.View(theme.For(false), true)
	}, 390, 844)
	t.Cleanup(tt.Close)

	// 1. Standard iPhone 15 Pro SafeArea (Dynamic Island top=59, Home Indicator bottom=34).
	tt.SetInsets(59, 0, 34, 0)
	tt.Frame()
	tt.Frame()

	cardRect, ok := tt.Find("外部转发内容")
	if !ok {
		t.Fatalf("expected share modal dialog visible, texts=%v", tt.Texts())
	}
	if cardRect.Y < 59 {
		t.Fatalf("share modal overlapped Dynamic Island safe top: Y=%v < 59", cardRect.Y)
	}
	if cardRect.X < 0 || cardRect.X+cardRect.W > 390 {
		t.Fatalf("share modal overflowed narrow width: rect=%+v", cardRect)
	}
	if cardRect.Y+cardRect.H > 844-34 {
		t.Fatalf("share modal overlapped Home Indicator safe bottom: rect=%+v", cardRect)
	}

	// 2. Simulate iOS soft keyboard appearing (SafeBottom jumps to 336pt).
	tt.SetInsets(59, 0, 336, 0)
	tt.Frame()
	tt.Frame()

	kbCardRect, ok := tt.Find("外部转发内容")
	if !ok {
		t.Fatalf("expected share modal visible with soft keyboard")
	}
	if kbCardRect.Y < 59 {
		t.Fatalf("share modal clipped above SafeTop under keyboard: Y=%v < 59", kbCardRect.Y)
	}
	if kbCardRect.Y+kbCardRect.H > 844-336 {
		t.Fatalf("share modal overlapped soft keyboard SafeBottom: bottom=%v > %v", kbCardRect.Y+kbCardRect.H, 844-336)
	}

	// Footer submit button must still be completely visible and above the keyboard!
	sendRect, ok := tt.Find("立即发送")
	if !ok {
		t.Fatalf("expected 立即发送 button visible under keyboard, texts=%v", tt.Texts())
	}
	if sendRect.Y+sendRect.H > 844-336 {
		t.Fatalf("立即发送 button obscured by keyboard: rect=%+v", sendRect)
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

func TestShareInboxIngestFileRetainsStagedFileOnUploadFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "lan route unreachable", http.StatusBadGateway)
	}))
	defer srv.Close()

	st := state.NewStore()
	cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	modal := shareinbox.NewModal(st, cl, shareinbox.Callbacks{})

	stagedDir := filepath.Join(t.TempDir(), "astrorder-incoming-share")
	if err := os.MkdirAll(stagedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	stagedFile := filepath.Join(stagedDir, "deadbeef-重要合同.pdf")
	if err := os.WriteFile(stagedFile, []byte("%PDF-1.7 sample"), 0o644); err != nil {
		t.Fatal(err)
	}

	modal.IngestFile(context.Background(), "iOS 外部应用", stagedFile)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var hasErrToast bool
		st.Read(func(s *state.State) {
			for _, toast := range s.Toasts {
				if toast.Kind == state.ToastError {
					hasErrToast = true
				}
			}
		})
		if hasErrToast {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if _, err := os.Stat(stagedFile); err != nil {
		t.Fatalf("staged share file must NOT be deleted on upload failure, stat err=%v", err)
	}
}
