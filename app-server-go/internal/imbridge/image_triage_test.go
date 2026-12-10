package imbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"astrorder.dev/app-server/internal/browser"
	"astrorder.dev/app-server/internal/store"
)

type fakeBotDispatcher struct {
	mu         sync.Mutex
	bots       []BotInfo
	dispatched []BotDispatchRequest
}

func (f *fakeBotDispatcher) ListBots(context.Context) ([]BotInfo, error) {
	return f.bots, nil
}

func (f *fakeBotDispatcher) DispatchBot(_ context.Context, req BotDispatchRequest) (*BotDispatchResult, error) {
	f.mu.Lock()
	f.dispatched = append(f.dispatched, req)
	f.mu.Unlock()
	return &BotDispatchResult{
		BotID:      req.Bot,
		BotName:    "运维排障专家",
		SessionKey: "antigravity::sess-bot-1",
		SessionID:  "sess-bot-1",
		AgentID:    "antigravity",
	}, nil
}

func makeIMTestPNG(t *testing.T, r, g, b uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 24, 24))
	for y := 0; y < 24; y++ {
		for x := 0; x < 24; x++ {
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestIMBridgeInboundImageAutoRouteAndSecretWarning(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Questions map[string]any `json:"questions"`
			Images    []string       `json:"images"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body.Images) == 0 {
			http.Error(w, "missing image", http.StatusBadRequest)
			return
		}
		answers := map[string]any{
			"category":                 map[string]any{"choice": "error_log", "confidence": 0.96},
			"privacy_risk":             map[string]any{"choice": "clear_secret", "confidence": 0.93},
			"needs_code_or_ops_action": map[string]any{"choice": "yes", "confidence": 0.95},
		}
		if body.Questions["best_bot"] != nil {
			answers["best_bot"] = map[string]any{"choice": "bot_0", "confidence": 0.92}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"answers": answers})
	}))
	defer srv.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "im_img.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	ctx := context.Background()
	_ = st.SetPreference(ctx, browser.JevConfigPreference, browser.JevConfig{
		Mode:        "official",
		CustomURL:   srv.URL,
		CustomModel: "google/gemini-decision-1",
	}, false)
	_ = st.SetPreference(ctx, "services:jev_api_key", "k", false)

	botDisp := &fakeBotDispatcher{
		bots: []BotInfo{
			{ID: "bot-ops", Name: "运维排障专家", Description: "排查线上日志、报错截图与 K8s 异常"},
		},
	}

	var submittedText string
	var submittedAtts []any
	svc := NewService(Options{
		Store:          st,
		AttachmentsDir: t.TempDir(),
		BotDispatcher:  botDisp,
		HTTPClient:     srv.Client(),
		SessionSubmit: func(_ context.Context, payload map[string]any) (map[string]any, error) {
			submittedText, _ = payload["text"].(string)
			submittedAtts, _ = payload["attachment_ids"].([]any)
			return map[string]any{"ok": true}, nil
		},
	})
	defer svc.Close(ctx)

	// Case 1: Unbound chat sends bare error screenshot -> auto-dispatched to bot-ops!
	svc.dispatchInboundMessage(ctx, InboundMessage{
		Channel:  ChannelWeChat,
		TargetID: "user-unbound-1",
		Attachments: []InboundAttachment{
			{FileName: "err.png", MediaType: "image/png", Data: makeIMTestPNG(t, 200, 10, 10)},
		},
	})

	botDisp.mu.Lock()
	dispatched := append([]BotDispatchRequest(nil), botDisp.dispatched...)
	botDisp.mu.Unlock()
	if len(dispatched) != 1 || dispatched[0].Bot != "bot-ops" {
		t.Fatalf("expected auto-dispatch to bot-ops, got %#v", dispatched)
	}
	if !strings.Contains(dispatched[0].Prompt, "报错日志/终端异常") || !strings.Contains(dispatched[0].Prompt, "星序视觉安全提示") {
		t.Fatalf("expected visual category + secret prompt hint, got %q", dispatched[0].Prompt)
	}
	if len(dispatched[0].AttachmentIDs) != 1 {
		t.Fatalf("expected 1 saved attachment, got %#v", dispatched[0].AttachmentIDs)
	}

	// Case 2: Bound chat sends bare image -> enriched prompt with category + secret prefix!
	svc.mu.Lock()
	svc.bindings[targetKey(ChannelTelegram, "chat-bound-1")] = ChatBinding{
		Channel:    ChannelTelegram,
		TargetID:   "chat-bound-1",
		SessionKey: "codex::sess-bound-1",
	}
	svc.mu.Unlock()

	svc.dispatchInboundMessage(ctx, InboundMessage{
		Channel:  ChannelTelegram,
		TargetID: "chat-bound-1",
		Attachments: []InboundAttachment{
			{FileName: "leak.png", MediaType: "image/png", Data: makeIMTestPNG(t, 10, 200, 10)},
		},
	})
	if !strings.Contains(submittedText, "报错日志/终端异常") || !strings.Contains(submittedText, "星序视觉安全提示") {
		t.Fatalf("expected bound chat enriched prompt, got %q", submittedText)
	}
	if len(submittedAtts) != 1 {
		t.Fatalf("expected 1 attachment submitted, got %#v", submittedAtts)
	}
}

func TestIMBridgeNotificationUrgencyGate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			State map[string]any `json:"state"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		msg, _ := body.State["message"].(string)
		choice := "normal_push"
		if strings.Contains(msg, "一切正常") {
			choice = "drop_noise"
		} else if strings.Contains(msg, "数据库主库宕机") {
			choice = "urgent_alert"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": map[string]any{
				"urgency": map[string]any{"choice": choice, "confidence": 0.95},
			},
		})
	}))
	defer srv.Close()

	var tgMessages []string
	var tgMu sync.Mutex
	tgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if txt, ok := payload["text"].(string); ok {
			tgMu.Lock()
			tgMessages = append(tgMessages, txt)
			tgMu.Unlock()
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1}}`))
	}))
	defer tgSrv.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "im_notif.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	ctx := context.Background()
	_ = st.SetPreference(ctx, browser.JevConfigPreference, browser.JevConfig{
		Mode:        "official",
		CustomURL:   srv.URL,
		CustomModel: "google/gemini-decision-1",
	}, false)
	_ = st.SetPreference(ctx, "services:jev_api_key", "k", false)

	svc := NewService(Options{
		Store:      st,
		HTTPClient: srv.Client(),
	})
	defer svc.Close(ctx)

	enabled := true
	svc.mu.Lock()
	svc.config.Telegram.Enabled = true
	svc.config.Telegram.APIBaseURL = tgSrv.URL
	svc.config.Telegram.DefaultChatID = "chat-notify-1"
	svc.config.Settings.Notifications = NotificationPolicy{
		Enabled:            &enabled,
		ForwardCompletions: true,
		ForwardFailures:    true,
		ForwardApprovals:   true,
	}
	svc.mu.Unlock()
	_ = svc.storage.SetSecrets(ctx, PluginID, map[string]string{secretKeyTelegramToken: "bot-tok"})

	// 1. Noise completion should be suppressed!
	svc.handleNotificationEvent(ctx, &store.Event{
		Type: "notification.created",
		Data: map[string]any{
			"kind":       "task_completed",
			"title":      "后台例行检查完成",
			"message":    "检查完成，一切正常，无任何变更",
			"agent_id":   "a1",
			"session_id": "s1",
		},
	})

	// 2. Urgent failure should be pushed with urgent tag!
	svc.handleNotificationEvent(ctx, &store.Event{
		Type: "notification.created",
		Data: map[string]any{
			"kind":       "task_failed",
			"title":      "生产巡检异常",
			"message":    "数据库主库宕机，连接池全部失败",
			"agent_id":   "a1",
			"session_id": "s2",
		},
	})

	// 3. Approval pending is NEVER suppressed even if message text sounds benign!
	svc.handleNotificationEvent(ctx, &store.Event{
		Type: "notification.created",
		Data: map[string]any{
			"kind":       "approval_pending",
			"title":      "等待审批",
			"message":    "一切正常请审批",
			"agent_id":   "a1",
			"session_id": "s3",
		},
	})

	tgMu.Lock()
	got := append([]string(nil), tgMessages...)
	tgMu.Unlock()
	if len(got) != 2 {
		t.Fatalf("expected 2 forwarded notifications (noise suppressed, urgent+approval sent), got %d: %#v", len(got), got)
	}
	if !strings.Contains(got[0], "🚨【紧急告警】") {
		t.Fatalf("expected urgent header on critical alert, got %q", got[0])
	}
	if !strings.Contains(got[1], "等待审批") {
		t.Fatalf("expected approval notification to bypass noise drop, got %q", got[1])
	}
}
