package imbridge

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/application"
	"astrorder.dev/app-server/internal/store"
	"github.com/coder/websocket"
)

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open test store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestEncodeQRPNGAndDataURL(t *testing.T) {
	pngBytes, err := EncodeQRPNG("https://open.weixin.qq.com/connect/qrconnect?appid=wx123456", 512)
	if err != nil {
		t.Fatalf("EncodeQRPNG: %v", err)
	}
	// PNG magic header: 89 50 4E 47 0D 0A 1A 0A
	if len(pngBytes) < 100 || !bytes.Equal(pngBytes[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		t.Fatalf("expected valid PNG bytes, got len=%d header=%x", len(pngBytes), pngBytes[:min(8, len(pngBytes))])
	}
	dataURL, err := EncodeQRDataURL("https://example.com/minigame-login", 256)
	if err != nil {
		t.Fatalf("EncodeQRDataURL: %v", err)
	}
	if !strings.HasPrefix(dataURL, "data:image/png;base64,") {
		t.Fatalf("unexpected data URL prefix: %s", dataURL[:min(40, len(dataURL))])
	}
}

func TestWeChatAES128ECBAndKeyDecoding(t *testing.T) {
	key := []byte("0123456789abcdef")
	plain := []byte("hello wechat minigame qr payload 1234567890")
	cipherBytes, err := encryptAES128ECB(plain, key)
	if err != nil {
		t.Fatalf("encryptAES128ECB: %v", err)
	}
	if len(cipherBytes)%16 != 0 {
		t.Fatalf("ciphertext not block-aligned: %d", len(cipherBytes))
	}
	dec, err := decryptAES128ECB(cipherBytes, key)
	if err != nil {
		t.Fatalf("decryptAES128ECB: %v", err)
	}
	if !bytes.Equal(dec, plain) {
		t.Fatalf("decrypted mismatch: got %q want %q", dec, plain)
	}

	hexKey := hex.EncodeToString(key)
	// Case 1: top-level hex32
	if k, err := decodeWeChatAESKey("", hexKey); err != nil || !bytes.Equal(k, key) {
		t.Fatalf("top-level hex decode failed: err=%v k=%x", err, k)
	}
	// Case 2: base64(raw16)
	if k, err := decodeWeChatAESKey(base64.StdEncoding.EncodeToString(key), ""); err != nil || !bytes.Equal(k, key) {
		t.Fatalf("base64(raw16) decode failed: err=%v k=%x", err, k)
	}
	// Case 3: base64(asciiHex32) — official openclaw-weixin outbound convention
	if k, err := decodeWeChatAESKey(base64.StdEncoding.EncodeToString([]byte(hexKey)), ""); err != nil || !bytes.Equal(k, key) {
		t.Fatalf("base64(hex32) decode failed: err=%v k=%x", err, k)
	}
}

func TestWeChatSendQREncryptsUploadsAndAutoFlushesPendingQueue(t *testing.T) {
	var (
		mu              sync.Mutex
		uploadedCipher  []byte
		uploadAESHex    string
		sentPayloads    []map[string]any
		updatesServed   bool
	)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/ilink/bot/get_bot_qrcode":
			writeJSON(w, http.StatusOK, map[string]any{
				"qrcode":             "qr-ticket-001",
				"qrcode_img_content": "https://ilink.weixin.qq.com/qr/test-login",
			})
		case r.URL.Path == "/ilink/bot/get_qrcode_status":
			writeJSON(w, http.StatusOK, map[string]any{
				"status":        "confirmed",
				"bot_token":     "wx-secret-token-xyz",
				"ilink_bot_id":  "bot001@im.bot",
				"ilink_user_id": "alice@im.wechat",
				"baseurl":       srv.URL,
			})
		case r.URL.Path == "/ilink/bot/getuploadurl":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			uploadAESHex, _ = body["aeskey"].(string)
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{
				"upload_param":    "up-param-1",
				"upload_full_url": srv.URL + "/cdn/upload",
			})
		case r.URL.Path == "/cdn/upload":
			raw, _ := io.ReadAll(r.Body)
			mu.Lock()
			uploadedCipher = raw
			mu.Unlock()
			w.Header().Set("x-encrypted-param", "dl-encrypted-param-999")
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/ilink/bot/sendmessage":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			sentPayloads = append(sentPayloads, body)
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"ret": 0, "errcode": 0})
		case r.URL.Path == "/ilink/bot/getupdates":
			mu.Lock()
			already := updatesServed
			updatesServed = true
			mu.Unlock()
			if !already {
				// Return empty first so we can test missing context_token queueing cleanly.
				writeJSON(w, http.StatusOK, map[string]any{"ret": 0, "get_updates_buf": "buf-1", "msgs": []any{}})
				return
			}
			time.Sleep(100 * time.Millisecond)
			writeJSON(w, http.StatusOK, map[string]any{"ret": 0, "get_updates_buf": "buf-1", "msgs": []any{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	st := openTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	svc := NewService(Options{
		Store:      st,
		HTTPClient: srv.Client(),
		Context:    ctx,
	})
	defer svc.Close(context.Background())

	// 1. QR login flow confirms & saves encrypted bot token.
	qrSess, err := svc.StartWeChatQRLogin(ctx, srv.URL)
	if err != nil {
		t.Fatalf("StartWeChatQRLogin: %v", err)
	}
	if !strings.HasPrefix(qrSess.QRImageURL, "data:image/png;base64,") {
		t.Fatalf("expected rendered QR data URL, got %q", qrSess.QRImageURL)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if svc.GetWeChatQRStatus().Status == "confirmed" {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if st := svc.GetWeChatQRStatus().Status; st != "confirmed" {
		t.Fatalf("expected QR status confirmed, got %q", st)
	}

	// 2. Push QR before any WeChat message arrives -> queued waiting for context_token!
	res, err := svc.Send(ctx, SendRequest{
		Channel:     ChannelWeChat,
		Kind:        SendKindQR,
		Content:     "https://mp.weixin.qq.com/minigame/publish?code=abc",
		Caption:     "微信小游戏发布扫码，长按直接识别",
		QueueOnMiss: true,
	})
	if err != nil {
		t.Fatalf("Send queued QR: %v", err)
	}
	if res.OK || !res.Queued || !res.Deliveries[0].NeedsWeChatPing {
		t.Fatalf("expected queued push waiting for WeChat ping, got %+v", res)
	}

	// 3. Simulate inbound WeChat user message -> refreshes context_token AND auto-flushes queued QR!
	svc.handleInboundMessage(ctx, InboundMessage{
		Channel:      ChannelWeChat,
		TargetID:     "alice@im.wechat",
		SenderID:     "alice@im.wechat",
		SenderName:   "Alice",
		MessageID:    "wx-msg-1",
		ContextToken: "ctx-tok-fresh-777",
		Text:         "/status",
	})

	mu.Lock()
	defer mu.Unlock()
	if len(uploadedCipher) == 0 || uploadAESHex == "" {
		t.Fatalf("expected encrypted QR uploaded to WeChat CDN on auto-flush")
	}
	// Verify CDN ciphertext decrypts back to a valid PNG!
	rawKey, err := hex.DecodeString(uploadAESHex)
	if err != nil {
		t.Fatalf("decode uploadAESHex: %v", err)
	}
	plainPNG, err := decryptAES128ECB(uploadedCipher, rawKey)
	if err != nil {
		t.Fatalf("decrypt uploaded CDN image: %v", err)
	}
	if !bytes.Equal(plainPNG[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		t.Fatalf("decrypted CDN payload is not a valid PNG")
	}

	// Verify we sent separate caption text_item + image_item with base64(hex32) aes_key!
	foundImageItem := false
	foundCaption := false
	for _, p := range sentPayloads {
		msg, _ := p["msg"].(map[string]any)
		if msg == nil {
			continue
		}
		if msg["context_token"] != "ctx-tok-fresh-777" {
			t.Fatalf("expected echoed context_token, got %v", msg["context_token"])
		}
		items, _ := msg["item_list"].([]any)
		for _, rawItem := range items {
			item, _ := rawItem.(map[string]any)
			if item["type"] == float64(wechatItemTypeText) {
				ti, _ := item["text_item"].(map[string]any)
				if strings.Contains(ti["text"].(string), "微信小游戏发布扫码") {
					foundCaption = true
				}
			}
			if item["type"] == float64(wechatItemTypeImage) {
				ii, _ := item["image_item"].(map[string]any)
				media, _ := ii["media"].(map[string]any)
				wantB64 := base64.StdEncoding.EncodeToString([]byte(uploadAESHex))
				if media["aes_key"] != wantB64 {
					t.Fatalf("image_item.media.aes_key = %v, want base64(hex32) = %s", media["aes_key"], wantB64)
				}
				if media["encrypt_query_param"] != "dl-encrypted-param-999" {
					t.Fatalf("unexpected encrypt_query_param: %v", media["encrypt_query_param"])
				}
				foundImageItem = true
			}
		}
	}
	if !foundCaption || !foundImageItem {
		t.Fatalf("expected both caption (%v) and image_item (%v) dispatched", foundCaption, foundImageItem)
	}
}

func TestDingTalkSendImageAndStreamCallback(t *testing.T) {
	var (
		mu           sync.Mutex
		sentMsgKeys  []string
		sentPhotoURL string
		wsAcked      bool
	)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0/oauth2/accessToken":
			writeJSON(w, http.StatusOK, map[string]any{"accessToken": "dt-token-1", "expireIn": 7200})
		case "/media/upload":
			writeJSON(w, http.StatusOK, map[string]any{"errcode": 0, "media_id": "@lADPTestMediaID123"})
		case "/v1.0/robot/oToMessages/batchSend":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mk, _ := body["msgKey"].(string)
			mp, _ := body["msgParam"].(string)
			mu.Lock()
			sentMsgKeys = append(sentMsgKeys, mk)
			if mk == "sampleImageMsg" {
				var parsed map[string]string
				_ = json.Unmarshal([]byte(mp), &parsed)
				sentPhotoURL = parsed["photoURL"]
			}
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"processQueryKey": "pq-1"})
		case "/v1.0/gateway/connections/open":
			wsEndpoint := "ws" + strings.TrimPrefix(srv.URL, "http") + "/stream"
			writeJSON(w, http.StatusOK, map[string]any{"endpoint": wsEndpoint, "ticket": "t-1"})
		case "/stream":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "done")
			// Send CALLBACK bot message
			frame := dingtalkStreamFrame{
				SpecVersion: "1.0",
				Type:        "CALLBACK",
				Headers: map[string]string{
					"messageId": "m-1",
					"topic":     dingtalkBotCallbackTopic,
				},
				Data: `{"msgId":"dt-100","conversationType":"1","senderStaffId":"staff007","senderNick":"LuWei","msgtype":"text","text":{"content":"帮我构建小游戏"}}`,
			}
			raw, _ := json.Marshal(frame)
			_ = conn.Write(r.Context(), websocket.MessageText, raw)
			_, ackRaw, err := conn.Read(r.Context())
			if err == nil && strings.Contains(string(ackRaw), `"code":200`) {
				mu.Lock()
				wsAcked = true
				mu.Unlock()
			}
			time.Sleep(150 * time.Millisecond)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	st := openTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	submitted := make(chan map[string]any, 2)
	svc := NewService(Options{
		Store:      st,
		HTTPClient: srv.Client(),
		Context:    ctx,
		SessionSubmit: func(_ context.Context, payload map[string]any) (map[string]any, error) {
			submitted <- payload
			return map[string]any{"state": "accepted"}, nil
		},
	})
	defer svc.Close(context.Background())

	svc.UpdateSettings(Settings{
		DefaultPushChannel: ChannelDingTalk,
		DefaultSessionKey:  "antigravity::sess-game",
	})

	enabled := true
	apiBase := srv.URL
	oapiBase := srv.URL
	cid := "ding-app-1"
	csec := "ding-secret-1"
	target := "user:staff007"
	if err := svc.UpdateDingTalkConfig(ctx, DingTalkConfigUpdate{
		Enabled:       &enabled,
		APIBaseURL:    &apiBase,
		OAPIBaseURL:   &oapiBase,
		ClientID:      &cid,
		ClientSecret:  &csec,
		DefaultTarget: &target,
	}); err != nil {
		t.Fatalf("UpdateDingTalkConfig: %v", err)
	}

	// Wait for Stream WS callback to submit into session
	select {
	case sub := <-submitted:
		if sub["session_id"] != "sess-game" || sub["text"] != "帮我构建小游戏" {
			t.Fatalf("unexpected submitted payload: %+v", sub)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for DingTalk Stream inbound callback")
	}

	// Send image via SendImage (media upload -> sampleImageMsg with media_id)
	tmpImg := filepath.Join(t.TempDir(), "qr.png")
	pngBytes, _ := EncodeQRPNG("https://dingtalk.test/qr", 256)
	_ = os.WriteFile(tmpImg, pngBytes, 0o644)

	res, err := svc.InvokeCapability(ctx, "send_image", map[string]any{
		"channel":   "dingtalk",
		"file_path": tmpImg,
		"caption":   "发布预览二维码",
	})
	if err != nil {
		t.Fatalf("InvokeCapability send_image: %v", err)
	}
	sendRes := res.(*SendResult)
	if !sendRes.OK {
		t.Fatalf("expected DingTalk image send ok, got %+v", sendRes)
	}

	mu.Lock()
	defer mu.Unlock()
	if !wsAcked {
		t.Fatal("expected DingTalk Stream callback ACK code 200")
	}
	if sentPhotoURL != "@lADPTestMediaID123" {
		t.Fatalf("expected sampleImageMsg photoURL=@lADPTestMediaID123, got %q (keys=%v)", sentPhotoURL, sentMsgKeys)
	}
}

func TestTelegramSendPhotoAndReplyForwardingOnCompletion(t *testing.T) {
	var (
		mu             sync.Mutex
		sentTexts      []string
		sentPhotoFound bool
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":     true,
				"result": map[string]any{"id": 1, "is_bot": true, "username": "astrorder_test_bot"},
			})
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			if txt, ok := body["text"].(string); ok {
				sentTexts = append(sentTexts, txt)
			}
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"message_id": 10}})
		case strings.HasSuffix(r.URL.Path, "/sendPhoto"):
			_ = r.ParseMultipartForm(4 << 20)
			file, _, err := r.FormFile("photo")
			if err == nil {
				defer file.Close()
				data, _ := io.ReadAll(file)
				if len(data) > 50 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
					mu.Lock()
					sentPhotoFound = true
					mu.Unlock()
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"message_id": 11}})
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			time.Sleep(100 * time.Millisecond)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": []any{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	st := openTestStore(t)
	hub := application.NewEventHub(st)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var submitted bool
	svc := NewService(Options{
		Store:      st,
		HTTPClient: srv.Client(),
		EventSub:   hub,
		EventPub:   hub,
		Context:    ctx,
		SessionSubmit: func(_ context.Context, payload map[string]any) (map[string]any, error) {
			mu.Lock()
			submitted = true
			mu.Unlock()
			return map[string]any{"state": "accepted"}, nil
		},
		HistoryReader: func(_ context.Context, agentID, sessionID string, limit int) ([]map[string]any, error) {
			mu.Lock()
			ok := submitted
			mu.Unlock()
			if !ok {
				return nil, nil
			}
			return []map[string]any{
				{"id": "msg-new-1", "role": "assistant", "kind": "message", "text": "小游戏打包已完成，版本号 1.0.8"},
			}, nil
		},
	})
	defer svc.Close(context.Background())

	enabled := true
	apiBase := srv.URL
	tok := "12345:tg-token"
	chatID := "998877"
	if err := svc.UpdateTelegramConfig(ctx, TelegramConfigUpdate{
		Enabled:       &enabled,
		APIBaseURL:    &apiBase,
		BotToken:      &tok,
		DefaultChatID: &chatID,
	}); err != nil {
		t.Fatalf("UpdateTelegramConfig: %v", err)
	}

	if _, err := svc.UpsertBinding(ctx, ChannelTelegram, "998877", "antigravity::sess-1"); err != nil {
		t.Fatalf("UpsertBinding: %v", err)
	}

	// 1. Send QR code via Telegram sendPhoto.
	sendRes, err := svc.Send(ctx, SendRequest{
		Channel: ChannelTelegram,
		Kind:    SendKindQR,
		Content: "https://t.me/test-qr",
		Caption: "测试二维码",
	})
	if err != nil || !sendRes.OK {
		t.Fatalf("Telegram Send QR failed: res=%+v err=%v", sendRes, err)
	}

	// 2. Inbound Telegram message -> triggers session -> notification.created forwards assistant reply back!
	svc.handleInboundMessage(ctx, InboundMessage{
		Channel:    ChannelTelegram,
		TargetID:   "998877",
		SenderID:   "998877",
		SenderName: "Tester",
		MessageID:  "tg-msg-1",
		Text:       "检查构建状态",
	})
	_ = hub.Publish(ctx, "notification.created", map[string]any{
		"kind":       "task_completed",
		"title":      "会话已完成",
		"agent_id":   "antigravity",
		"session_id": "sess-1",
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		got := len(sentTexts) > 0
		mu.Unlock()
		if got {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	mu.Lock()
	defer mu.Unlock()
	if !sentPhotoFound {
		t.Fatal("expected valid PNG uploaded to Telegram sendPhoto")
	}
	if len(sentTexts) == 0 || !strings.Contains(sentTexts[0], "小游戏打包已完成") {
		t.Fatalf("expected forwarded assistant reply to Telegram, got %v", sentTexts)
	}

	// Verify embedded skill & HTTP overview
	skills := svc.Skills()
	if len(skills) != 1 || skills[0].Name != "astrorder-im-bridge" || !strings.Contains(skills[0].Content, "send_image") {
		t.Fatalf("unexpected embedded skill: %+v", skills)
	}
	rec := httptest.NewRecorder()
	svc.ServeExtension(rec, httptest.NewRequest(http.MethodGet, "/api/v1/ext/im-bridge/overview", nil), "/overview")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"wechat"`) {
		t.Fatalf("unexpected overview response: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAutoForwardSourceURLAttachmentAndShareTargets(t *testing.T) {
	var (
		mu          sync.Mutex
		sentMethods []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"id": 1, "is_bot": true, "username": "share_bot"}})
		case strings.HasSuffix(r.URL.Path, "/sendPhoto"):
			mu.Lock()
			sentMethods = append(sentMethods, "sendPhoto")
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"message_id": 21}})
		case strings.HasSuffix(r.URL.Path, "/sendDocument"):
			mu.Lock()
			sentMethods = append(sentMethods, "sendDocument")
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"message_id": 22}})
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			time.Sleep(100 * time.Millisecond)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": []any{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	st := openTestStore(t)
	attDir := t.TempDir()
	// Store a real PDF attachment on disk and in SQLite.
	blobName := "abc123.blob"
	if err := os.WriteFile(filepath.Join(attDir, blobName), []byte("%PDF-1.4 fake report"), 0o600); err != nil {
		t.Fatalf("write attachment blob: %v", err)
	}
	if _, err := st.AddAttachment(context.Background(), map[string]any{
		"id": "att-pdf-1", "name": "report.pdf", "media_type": "application/pdf",
		"size": int64(20), "storage_name": blobName, "source_path": nil,
	}); err != nil {
		t.Fatalf("AddAttachment: %v", err)
	}

	// Write a PNG file to disk for /api/v1/files/raw forwarding.
	pngPath := filepath.Join(t.TempDir(), "shot.png")
	pngBytes, _ := EncodeQRPNG("https://example.com", 256)
	if err := os.WriteFile(pngPath, pngBytes, 0o644); err != nil {
		t.Fatalf("write png: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc := NewService(Options{
		Store:          st,
		AttachmentsDir: attDir,
		HTTPClient:     srv.Client(),
		Context:        ctx,
	})
	defer svc.Close(context.Background())

	enabled := true
	apiBase := srv.URL
	tok := "tg-secret"
	chatID := "555"
	_ = svc.UpdateTelegramConfig(ctx, TelegramConfigUpdate{Enabled: &enabled, APIBaseURL: &apiBase, BotToken: &tok, DefaultChatID: &chatID})

	// 1. /share-targets reports Telegram ready.
	rec := httptest.NewRecorder()
	svc.ServeExtension(rec, httptest.NewRequest(http.MethodGet, "/api/v1/ext/im-bridge/share-targets", nil), "/share-targets")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"发到Telegram"`) {
		t.Fatalf("unexpected share-targets response: %d %s", rec.Code, rec.Body.String())
	}

	// 2. source_url=/api/v1/files/raw?path=<png> with kind=auto -> dispatches sendPhoto!
	resImg, err := svc.Send(ctx, SendRequest{
		Channel:   ChannelTelegram,
		Kind:      SendKindAuto,
		SourceURL: "/api/v1/files/raw?path=" + pngPath,
	})
	if err != nil || !resImg.OK || resImg.Kind != SendKindImage {
		t.Fatalf("expected auto image forward, got res=%+v err=%v", resImg, err)
	}

	// 3. source_url=/api/v1/attachments/att-pdf-1 with kind=auto -> dispatches sendDocument!
	resFile, err := svc.Send(ctx, SendRequest{
		Channel:   ChannelTelegram,
		Kind:      SendKindAuto,
		SourceURL: "/api/v1/attachments/att-pdf-1",
	})
	if err != nil || !resFile.OK || resFile.Kind != SendKindFile {
		t.Fatalf("expected auto file forward, got res=%+v err=%v", resFile, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(sentMethods) != 2 || sentMethods[0] != "sendPhoto" || sentMethods[1] != "sendDocument" {
		t.Fatalf("unexpected Telegram methods: %v", sentMethods)
	}
}

type stubBotDispatcher struct {
	mu          sync.Mutex
	bots        []BotInfo
	dispatched  []string
	requests    []BotDispatchRequest
	nextSession int
}

func (d *stubBotDispatcher) ListBots(_ context.Context) ([]BotInfo, error) {
	return d.bots, nil
}

func (d *stubBotDispatcher) DispatchBot(_ context.Context, req BotDispatchRequest) (*BotDispatchResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.nextSession++
	d.dispatched = append(d.dispatched, req.Bot+":"+req.Prompt)
	d.requests = append(d.requests, req)
	botID := "bot-1"
	botSlug := "video"
	botName := "视频制作 Bot"
	botWS := ""
	for _, b := range d.bots {
		if b.ID == req.Bot || strings.EqualFold(b.Slug, req.Bot) || strings.EqualFold(b.Name, req.Bot) {
			botID = b.ID
			botSlug = b.Slug
			botName = b.Name
			botWS = b.Workspace
			break
		}
	}
	sid := fmt.Sprintf("sess-bot-%d", d.nextSession)
	return &BotDispatchResult{
		BotID:        botID,
		BotSlug:      botSlug,
		BotName:      botName,
		BotWorkspace: botWS,
		SessionKey:   "antigravity::" + sid,
		SessionID:    sid,
		AgentID:      "antigravity",
		SessionTitle: firstNonEmpty(req.Title, req.Prompt),
	}, nil
}

func TestFrozenSessionsSnapshotAndRichSlashCommands(t *testing.T) {
	var (
		mu             sync.Mutex
		replies        []string
		photoCount     int
		submittedCmds  []map[string]any
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"id": 1, "is_bot": true, "username": "cmd_bot"}})
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			if txt, ok := body["text"].(string); ok {
				replies = append(replies, txt)
			}
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"message_id": 1}})
		case strings.HasSuffix(r.URL.Path, "/sendPhoto"):
			mu.Lock()
			photoCount++
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"message_id": 2}})
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			time.Sleep(100 * time.Millisecond)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": []any{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	st := openTestStore(t)
	wsDir := t.TempDir()
	pngBytes, _ := EncodeQRPNG("https://example.com/get", 256)
	_ = os.WriteFile(filepath.Join(wsDir, "out.png"), pngBytes, 0o644)

	// Seed two sessions: A newer (10:00), B older (09:00)
	_, _ = st.UpsertSession(context.Background(), map[string]any{
		"id": "sess-a", "agent_id": "antigravity", "title": "Session Alpha",
		"workspace": wsDir, "status": "idle", "updated_at": "2026-12-01T10:00:00Z",
	})
	_, _ = st.UpsertSession(context.Background(), map[string]any{
		"id": "sess-b", "agent_id": "codex", "title": "Session Beta",
		"workspace": wsDir, "status": "running", "updated_at": "2026-12-01T09:00:00Z",
	})
	// Seed a pending approval directly in workspace_preferences
	_ = st.SetPreference(context.Background(), `approval:["codex","sess-b","ap-42"]`, map[string]any{
		"id": "ap-42", "agent_id": "codex", "session_id": "sess-b",
		"state": "pending", "title": "运行发布脚本", "detail": "npm run publish",
	}, true)

	botDisp := &stubBotDispatcher{
		bots: []BotInfo{{ID: "bot-1", Slug: "video", Name: "视频制作 Bot", Description: "生成宣传片"}},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc := NewService(Options{
		Store:         st,
		HTTPClient:    srv.Client(),
		BotDispatcher: botDisp,
		Context:       ctx,
		SessionSubmit: func(_ context.Context, payload map[string]any) (map[string]any, error) {
			mu.Lock()
			submittedCmds = append(submittedCmds, payload)
			mu.Unlock()
			return map[string]any{"state": "accepted"}, nil
		},
		HistoryReader: func(_ context.Context, agentID, sessionID string, limit int) ([]map[string]any, error) {
			return []map[string]any{
				{"role": "user", "kind": "message", "text": "编译好了吗"},
				{"role": "assistant", "kind": "message", "text": "已完成编译，产物在 out.png"},
			}, nil
		},
	})
	defer svc.Close(context.Background())

	enabled := true
	apiBase := srv.URL
	tok := "tg-cmd"
	chatID := "777"
	_ = svc.UpdateTelegramConfig(ctx, TelegramConfigUpdate{Enabled: &enabled, APIBaseURL: &apiBase, BotToken: &tok, DefaultChatID: &chatID})

	sendCmd := func(id, txt string) string {
		svc.handleInboundMessage(ctx, InboundMessage{
			Channel: ChannelTelegram, TargetID: "777", SenderID: "777", MessageID: id, Text: txt,
		})
		mu.Lock()
		defer mu.Unlock()
		if len(replies) == 0 {
			return ""
		}
		return replies[len(replies)-1]
	}

	// 1. /sessions freezes [1: Session Alpha, 2: Session Beta]
	listOut := sendCmd("c1", "/sessions")
	if !strings.Contains(listOut, "1. ⚪ Session Alpha") || !strings.Contains(listOut, "2. 🟢 Session Beta") {
		t.Fatalf("unexpected /sessions output: %s", listOut)
	}

	// 2. Now Session Beta updates to 11:00 (live order flips to [Beta, Alpha]!)
	_, _ = st.UpdateSession(context.Background(), "codex", "sess-b", map[string]any{
		"updated_at": "2026-12-01T11:00:00Z",
	})

	// 3. /use 1 MUST STILL bind Session Alpha from the frozen snapshot!
	useOut := sendCmd("c2", "/use 1")
	if !strings.Contains(useOut, "Session Alpha") {
		t.Fatalf("expected /use 1 to bind frozen Session Alpha, got: %s", useOut)
	}
	if bound := svc.resolveBoundSessionKey(ChannelTelegram, "777"); bound != "antigravity::sess-a" {
		t.Fatalf("bound session = %q, want antigravity::sess-a", bound)
	}

	// 4. Snapshot was consumed by /use -> another /use 2 without /sessions should refuse cleanly
	staleOut := sendCmd("c3", "/use 2")
	if !strings.Contains(staleOut, "先发送 /sessions") {
		t.Fatalf("expected snapshot-required prompt after /use, got: %s", staleOut)
	}

	// 5. /running lists only running Session Beta and freezes it
	runOut := sendCmd("c4", "/running")
	if !strings.Contains(runOut, "1. 🟢 Session Beta") || strings.Contains(runOut, "Session Alpha") {
		t.Fatalf("unexpected /running output: %s", runOut)
	}

	// 6. /last reads recent messages on bound Session Alpha
	lastOut := sendCmd("c5", "/last 2")
	if !strings.Contains(lastOut, "已完成编译") {
		t.Fatalf("unexpected /last output: %s", lastOut)
	}

	// 7. /queue, /stop, /approvals + /ok 1
	_ = sendCmd("c6", "/queue 下一步跑单测")
	_ = sendCmd("c7", "/stop")
	apOut := sendCmd("c8", "/approvals")
	if !strings.Contains(apOut, "运行发布脚本") {
		t.Fatalf("unexpected /approvals output: %s", apOut)
	}
	okOut := sendCmd("c9", "/ok 1")
	if !strings.Contains(okOut, "已批准") {
		t.Fatalf("unexpected /ok 1 output: %s", okOut)
	}

	// 8. /get out.png sends photo directly to chat
	_ = sendCmd("c10", "/get out.png")

	// 9. /bots + /bot 1 <prompt>
	botsOut := sendCmd("c11", "/bots")
	if !strings.Contains(botsOut, "1. 视频制作 Bot") {
		t.Fatalf("unexpected /bots output: %s", botsOut)
	}
	botRunOut := sendCmd("c12", "/bot 1 做一个片头")
	if !strings.Contains(botRunOut, "已派单") {
		t.Fatalf("unexpected /bot output: %s", botRunOut)
	}
	if len(botDisp.dispatched) != 1 || botDisp.dispatched[0] != "video:做一个片头" {
		t.Fatalf("unexpected bot dispatch: %v", botDisp.dispatched)
	}

	mu.Lock()
	defer mu.Unlock()
	if photoCount != 1 {
		t.Fatalf("expected /get out.png to send 1 photo, got %d", photoCount)
	}
	if len(submittedCmds) != 3 {
		t.Fatalf("expected 3 submitted commands (enqueue, stop, approve), got %d: %+v", len(submittedCmds), submittedCmds)
	}
	if submittedCmds[0]["action"] != "enqueue" || submittedCmds[1]["action"] != "stop" || submittedCmds[2]["action"] != "approve" || submittedCmds[2]["target_id"] != "ap-42" {
		t.Fatalf("unexpected submitted actions: %+v", submittedCmds)
	}
}

func TestBoundSessionKeysAndShareTargetsEndpoint(t *testing.T) {
	st := openTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	svc := NewService(Options{
		Store:   st,
		Context: ctx,
	})
	defer svc.Close(context.Background())

	// No channels enabled -> BoundSessionKeys must be empty even if bindings exist.
	_, err := svc.UpsertBinding(ctx, ChannelWeChat, "wx-user-1", "ikaros::sess-wechat")
	if err != nil {
		t.Fatalf("UpsertBinding wechat: %v", err)
	}
	_, err = svc.UpsertBinding(ctx, ChannelTelegram, "tg-chat-1", "codex::sess-tg")
	if err != nil {
		t.Fatalf("UpsertBinding telegram: %v", err)
	}
	if keys := svc.BoundSessionKeys(); len(keys) != 0 {
		t.Fatalf("expected 0 bound keys when no channels enabled, got %v", keys)
	}

	// Enable WeChat + set DefaultSessionKey -> returns WeChat bound session + default session (not disabled Telegram).
	enabled := true
	_ = svc.UpdateWeChatConfig(ctx, WeChatConfigUpdate{Enabled: &enabled})
	svc.UpdateSettings(Settings{DefaultSessionKey: "antigravity::sess-default"})

	keys := svc.BoundSessionKeys()
	want := []string{"antigravity::sess-default", "ikaros::sess-wechat"}
	if len(keys) != len(want) || keys[0] != want[0] || keys[1] != want[1] {
		t.Fatalf("BoundSessionKeys() = %v, want %v", keys, want)
	}

	// Verify /share-targets HTTP response exposes bound_session_keys.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/ext/im-bridge/share-targets", nil)
	svc.ServeExtension(rec, req, "/share-targets")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /share-targets status=%d body=%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Targets          []ShareTarget `json:"targets"`
		BoundSessionKeys []string      `json:"bound_session_keys"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal /share-targets: %v", err)
	}
	if len(payload.BoundSessionKeys) != 2 || payload.BoundSessionKeys[1] != "ikaros::sess-wechat" {
		t.Fatalf("unexpected HTTP bound_session_keys: %v", payload.BoundSessionKeys)
	}

	// Unbinding removes it immediately; disabling plugin clears all.
	svc.DeleteBinding("wechat:wx-user-1")
	if after := svc.BoundSessionKeys(); len(after) != 1 || after[0] != "antigravity::sess-default" {
		t.Fatalf("expected only default session after unbind, got %v", after)
	}
	svc.OnEnabledChanged(ctx, false)
	if afterDisable := svc.BoundSessionKeys(); len(afterDisable) != 0 {
		t.Fatalf("expected 0 bound keys after plugin disable, got %v", afterDisable)
	}
}

func TestGlobalAndPerChannelNotificationOptOut(t *testing.T) {
	var (
		mu      sync.Mutex
		wxTexts []string
		tgTexts []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/ilink/bot/sendmessage":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if msg, ok := body["msg"].(map[string]any); ok {
				if items, ok := msg["item_list"].([]any); ok {
					for _, raw := range items {
						if item, ok := raw.(map[string]any); ok {
							if ti, ok := item["text_item"].(map[string]any); ok {
								if txt, ok := ti["text"].(string); ok {
									mu.Lock()
									wxTexts = append(wxTexts, txt)
									mu.Unlock()
								}
							}
						}
					}
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{"ret": 0, "errcode": 0})
		case r.URL.Path == "/ilink/bot/getupdates":
			time.Sleep(100 * time.Millisecond)
			writeJSON(w, http.StatusOK, map[string]any{"ret": 0, "get_updates_buf": "b1", "msgs": []any{}})
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"id": 1, "is_bot": true, "username": "notify_bot"}})
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if txt, ok := body["text"].(string); ok {
				mu.Lock()
				tgTexts = append(tgTexts, txt)
				mu.Unlock()
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"message_id": 1}})
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			time.Sleep(100 * time.Millisecond)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": []any{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	st := openTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var submitted bool
	svc := NewService(Options{
		Store:      st,
		HTTPClient: srv.Client(),
		Context:    ctx,
		SessionSubmit: func(_ context.Context, payload map[string]any) (map[string]any, error) {
			mu.Lock()
			submitted = true
			mu.Unlock()
			return map[string]any{"state": "accepted"}, nil
		},
		HistoryReader: func(_ context.Context, agentID, sessionID string, limit int) ([]map[string]any, error) {
			mu.Lock()
			ok := submitted
			mu.Unlock()
			if !ok {
				return nil, nil
			}
			return []map[string]any{
				{"id": "msg-wx-active-1", "role": "assistant", "kind": "message", "text": "直接对话回复仍可送达"},
			}, nil
		},
	})
	defer svc.Close(context.Background())

	enabled := true
	wxMuted := true
	tgUnmuted := false
	baseURL := srv.URL
	wxTok := "wx-token"
	wxUser := "alice@im.wechat"
	tgTok := "tg-token"
	tgChat := "123456"

	if err := svc.UpdateWeChatConfig(ctx, WeChatConfigUpdate{
		Enabled:           &enabled,
		BaseURL:           &baseURL,
		BotToken:          &wxTok,
		DefaultUserID:     &wxUser,
		MuteNotifications: &wxMuted,
	}); err != nil {
		t.Fatalf("UpdateWeChatConfig: %v", err)
	}
	// Prime WeChat context_token so outbound WeChat delivery succeeds when invoked.
	svc.mu.Lock()
	svc.wechatContexts[wxUser] = WeChatContextRecord{
		UserID:       wxUser,
		ContextToken: "ctx-tok-active",
		UpdatedAt:    nowISO(),
	}
	svc.mu.Unlock()

	if err := svc.UpdateTelegramConfig(ctx, TelegramConfigUpdate{
		Enabled:           &enabled,
		APIBaseURL:        &baseURL,
		BotToken:          &tgTok,
		DefaultChatID:     &tgChat,
		MuteNotifications: &tgUnmuted,
	}); err != nil {
		t.Fatalf("UpdateTelegramConfig: %v", err)
	}

	// 1. DefaultPushChannel = "wechat", but WeChat has MuteNotifications=true -> proactive alert skipped.
	masterOn := true
	svc.UpdateSettings(Settings{
		DefaultPushChannel: ChannelWeChat,
		Notifications: NotificationPolicy{
			Enabled:          &masterOn,
			ForwardApprovals: true,
			ForwardFailures:  true,
		},
	})
	svc.handleNotificationEvent(ctx, &store.Event{
		Type: "notification.created",
		Data: map[string]any{
			"kind":       "approval_pending",
			"title":      "等待审批",
			"message":    "确认部署",
			"agent_id":   "codex",
			"session_id": "s-muted-wx",
		},
	})
	mu.Lock()
	if len(wxTexts) != 0 || len(tgTexts) != 0 {
		t.Fatalf("expected 0 notifications when WeChat is muted and selected as default, got wx=%v tg=%v", wxTexts, tgTexts)
	}
	mu.Unlock()

	// 2. Explicit manual Send to WeChat MUST still deliver even while WeChat notifications are muted.
	res, err := svc.Send(ctx, SendRequest{
		Channel: ChannelWeChat,
		Kind:    SendKindText,
		Text:    "手动发消息到微信",
	})
	if err != nil || !res.OK {
		t.Fatalf("expected explicit Send to muted WeChat to succeed, got res=%+v err=%v", res, err)
	}
	mu.Lock()
	if len(wxTexts) != 1 || wxTexts[0] != "手动发消息到微信" {
		t.Fatalf("expected explicit WeChat text delivered, got %v", wxTexts)
	}
	wxTexts = nil
	mu.Unlock()

	// 3. DefaultPushChannel = "" (auto) or "all": skips muted WeChat and delivers to unmuted Telegram.
	svc.UpdateSettings(Settings{
		DefaultPushChannel: "",
		Notifications: NotificationPolicy{
			Enabled:          &masterOn,
			ForwardApprovals: true,
		},
	})
	svc.handleNotificationEvent(ctx, &store.Event{
		Type: "notification.created",
		Data: map[string]any{
			"kind":       "approval_pending",
			"title":      "等待审批",
			"message":    "自动路由至未静音通道",
			"agent_id":   "codex",
			"session_id": "s-auto",
		},
	})
	mu.Lock()
	if len(wxTexts) != 0 || len(tgTexts) != 1 || !strings.Contains(tgTexts[0], "自动路由至未静音通道") {
		t.Fatalf("expected auto mode to skip muted WeChat and deliver to Telegram, got wx=%v tg=%v", wxTexts, tgTexts)
	}
	tgTexts = nil
	mu.Unlock()

	// 4. Global master switch Enabled = false blocks ALL proactive notifications even on unmuted Telegram.
	masterOff := false
	svc.UpdateSettings(Settings{
		DefaultPushChannel: "all",
		Notifications: NotificationPolicy{
			Enabled:            &masterOff,
			ForwardApprovals:   true,
			ForwardCompletions: true,
			ForwardFailures:    true,
		},
	})
	svc.handleNotificationEvent(ctx, &store.Event{
		Type: "notification.created",
		Data: map[string]any{
			"kind":       "task_failed",
			"title":      "任务失败",
			"message":    "全局总开关已关闭",
			"agent_id":   "codex",
			"session_id": "s-global-off",
		},
	})
	mu.Lock()
	if len(wxTexts) != 0 || len(tgTexts) != 0 {
		t.Fatalf("expected 0 notifications when global master toggle is off, got wx=%v tg=%v", wxTexts, tgTexts)
	}
	mu.Unlock()

	// 5. Active inbound chat reply route MUST still work even when global master switch is off and WeChat is muted!
	if _, err := svc.UpsertBinding(ctx, ChannelWeChat, wxUser, "antigravity::sess-chat"); err != nil {
		t.Fatalf("UpsertBinding: %v", err)
	}
	svc.handleInboundMessage(ctx, InboundMessage{
		Channel:      ChannelWeChat,
		TargetID:     wxUser,
		SenderID:     wxUser,
		MessageID:    "wx-in-1",
		ContextToken: "ctx-tok-active",
		Text:         "帮我看下日志",
	})
	svc.handleNotificationEvent(ctx, &store.Event{
		Type: "notification.created",
		Data: map[string]any{
			"kind":       "task_completed",
			"title":      "已完成",
			"agent_id":   "antigravity",
			"session_id": "sess-chat",
		},
	})
	mu.Lock()
	if len(wxTexts) != 1 || !strings.Contains(wxTexts[0], "直接对话回复仍可送达") {
		t.Fatalf("expected active IM conversation reply to bypass mute/master-off, got %v", wxTexts)
	}
	mu.Unlock()

	// 6. Verify persisted state survives service reload (Enabled=false & WeChat.MuteNotifications=true).
	_ = svc.Close(context.Background())
	reloaded := NewService(Options{
		Store:      st,
		HTTPClient: srv.Client(),
		Context:    ctx,
	})
	defer reloaded.Close(context.Background())
	ov := reloaded.Overview(ctx)
	if ov.Config.Settings.Notifications.IsEnabled() {
		t.Fatal("expected reloaded Notifications.Enabled to remain false")
	}
	if !ov.Config.WeChat.MuteNotifications {
		t.Fatal("expected reloaded WeChat.MuteNotifications to remain true")
	}
}

func TestPendingReplyFreshnessLiveFallbackAndFailureHandling(t *testing.T) {
	var mu sync.Mutex
	var wxTexts []string
	var historyMsgs []map[string]any
	var postSubmitReadCount int
	var onHistoryRead func(readIdx int) []map[string]any
	var lastCmdID string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ilink/bot/getupdates":
			time.Sleep(100 * time.Millisecond)
			writeJSON(w, http.StatusOK, map[string]any{"ret": 0, "msgs": []any{}, "get_updates_buf": "buf"})
		case "/ilink/bot/sendmessage":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if msgObj, ok := body["msg"].(map[string]any); ok {
				if items, ok := msgObj["item_list"].([]any); ok {
					for _, raw := range items {
						if it, ok := raw.(map[string]any); ok {
							if ti, ok := it["text_item"].(map[string]any); ok {
								if txt, ok := ti["text"].(string); ok {
									mu.Lock()
									wxTexts = append(wxTexts, txt)
									mu.Unlock()
								}
							}
						}
					}
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{"ret": 0})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	st := openTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	svc := NewService(Options{
		Store:      st,
		HTTPClient: srv.Client(),
		Context:    ctx,
		SessionSubmit: func(_ context.Context, payload map[string]any) (map[string]any, error) {
			mu.Lock()
			lastCmdID, _ = payload["id"].(string)
			postSubmitReadCount = 0
			mu.Unlock()
			return map[string]any{"state": "accepted"}, nil
		},
		HistoryReader: func(_ context.Context, agentID, sessionID string, limit int) ([]map[string]any, error) {
			mu.Lock()
			defer mu.Unlock()
			if onHistoryRead != nil {
				postSubmitReadCount++
				return onHistoryRead(postSubmitReadCount), nil
			}
			out := make([]map[string]any, len(historyMsgs))
			copy(out, historyMsgs)
			return out, nil
		},
	})
	svc.historyRetryDelays = []time.Duration{5 * time.Millisecond, 5 * time.Millisecond}
	defer svc.Close(context.Background())

	enabled := true
	baseURL := srv.URL
	wxTok := "wx-token"
	wxUser := "luwei@im.wechat"
	if err := svc.UpdateWeChatConfig(ctx, WeChatConfigUpdate{
		Enabled:       &enabled,
		BaseURL:       &baseURL,
		BotToken:      &wxTok,
		DefaultUserID: &wxUser,
	}); err != nil {
		t.Fatalf("UpdateWeChatConfig: %v", err)
	}
	svc.mu.Lock()
	svc.wechatContexts[wxUser] = WeChatContextRecord{
		UserID:       wxUser,
		ContextToken: "ctx-tok",
		UpdatedAt:    nowISO(),
	}
	svc.mu.Unlock()
	if _, err := svc.UpsertBinding(ctx, ChannelWeChat, wxUser, "ssh-antigravity::sess-wx"); err != nil {
		t.Fatalf("UpsertBinding: %v", err)
	}

	staleHistory := []map[string]any{
		{"id": "u-old", "role": "user", "kind": "message", "text": "在吗"},
		{"id": "a-1308", "role": "assistant", "kind": "message", "text": "在的（13:08），消息收到了！有什么需要我处理的？"},
	}

	popReplies := func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := append([]string(nil), wxTexts...)
		wxTexts = nil
		return out
	}

	// A. Live transient error (e.g. agy unknown model key) NOT persisted in history:
	// MUST forward live error text and NEVER echo yesterday's 13:08 reply!
	mu.Lock()
	historyMsgs = staleHistory
	onHistoryRead = nil
	mu.Unlock()
	svc.handleInboundMessage(ctx, InboundMessage{
		Channel:      ChannelWeChat,
		TargetID:     wxUser,
		SenderID:     wxUser,
		MessageID:    "wx-err-1",
		ContextToken: "ctx-tok",
		Text:         "https://x.com/yetone/status/123 下载这个视频发给我",
	})
	svc.handleLiveMessageEvent(&store.Event{
		Type:      "message.upsert",
		AgentID:   "ssh-antigravity",
		SessionID: "sess-wx",
		Data: map[string]any{
			"id":   "antigravity:sess-wx:live:4",
			"role": "assistant",
			"kind": "message",
			"text": "\n⚠ failed to construct executor: unknown model key MODEL_PLACEHOLDER_M535: model not found\n",
		},
	})
	svc.handleNotificationEvent(ctx, &store.Event{
		Type: "notification.created",
		Data: map[string]any{
			"kind":       "task_completed",
			"title":      "会话已完成",
			"message":    "微信渠道 · 会话已完成",
			"source":     "command.upsert",
			"turn_id":    lastCmdID,
			"agent_id":   "ssh-antigravity",
			"session_id": "sess-wx",
		},
	})
	got := popReplies()
	if len(got) != 1 || !strings.Contains(got[0], "MODEL_PLACEHOLDER_M535") || strings.Contains(got[0], "13:08") {
		t.Fatalf("scenario A: expected live executor error instead of stale 13:08 reply, got %v", got)
	}

	// B. Stale persisted history with NO live message -> honest fallback, NEVER stale 13:08 reply.
	svc.handleInboundMessage(ctx, InboundMessage{
		Channel:      ChannelWeChat,
		TargetID:     wxUser,
		SenderID:     wxUser,
		MessageID:    "wx-stale-2",
		ContextToken: "ctx-tok",
		Text:         "再试一次",
	})
	svc.handleNotificationEvent(ctx, &store.Event{
		Type: "notification.created",
		Data: map[string]any{
			"kind":       "task_completed",
			"title":      "会话已完成",
			"message":    "微信渠道 · 会话已完成",
			"agent_id":   "ssh-antigravity",
			"session_id": "sess-wx",
		},
	})
	got = popReplies()
	if len(got) != 1 || strings.Contains(got[0], "13:08") || !strings.Contains(got[0], "未获取到本轮新回复") {
		t.Fatalf("scenario B: expected honest fallback instead of stale 13:08 reply, got %v", got)
	}

	// C. Delayed history persistence flush -> retry picks up fresh assistant message.
	mu.Lock()
	onHistoryRead = func(readIdx int) []map[string]any {
		// readIdx 1 is the pre-submit baseline snapshot, readIdx 2 is the first post-completion
		// read (still stale), readIdx 3 simulates flushed persisted history.
		if readIdx <= 2 {
			return staleHistory
		}
		return append(append([]map[string]any{}, staleHistory...),
			map[string]any{"id": "u-new-3", "role": "user", "kind": "message", "text": "下载视频"},
			map[string]any{"id": "a-new-3", "role": "assistant", "kind": "message", "text": "视频已下载完成！"},
		)
	}
	mu.Unlock()
	svc.handleInboundMessage(ctx, InboundMessage{
		Channel:      ChannelWeChat,
		TargetID:     wxUser,
		SenderID:     wxUser,
		MessageID:    "wx-lag-3",
		ContextToken: "ctx-tok",
		Text:         "下载视频",
	})
	svc.handleNotificationEvent(ctx, &store.Event{
		Type: "notification.created",
		Data: map[string]any{
			"kind":       "task_completed",
			"title":      "会话已完成",
			"agent_id":   "ssh-antigravity",
			"session_id": "sess-wx",
		},
	})
	got = popReplies()
	if len(got) != 1 || got[0] != "视频已下载完成！" {
		t.Fatalf("scenario C: expected retried fresh assistant reply, got %v", got)
	}

	// D. task_failed MUST report failure (+ live delta if any) and NEVER echo stale persisted history.
	mu.Lock()
	historyMsgs = staleHistory
	onHistoryRead = nil
	mu.Unlock()
	svc.handleInboundMessage(ctx, InboundMessage{
		Channel:      ChannelWeChat,
		TargetID:     wxUser,
		SenderID:     wxUser,
		MessageID:    "wx-fail-4",
		ContextToken: "ctx-tok",
		Text:         "跑一下测试",
	})
	svc.handleLiveMessageEvent(&store.Event{
		Type:      "message.delta",
		AgentID:   "ssh-antigravity",
		SessionID: "sess-wx",
		Data:      map[string]any{"id": "live-delta-1", "role": "assistant", "kind": "message", "text": "正在检查"},
	})
	svc.handleLiveMessageEvent(&store.Event{
		Type:      "message.delta",
		AgentID:   "ssh-antigravity",
		SessionID: "sess-wx",
		Data:      map[string]any{"id": "live-delta-1", "role": "assistant", "kind": "message", "text": "... 连接断开"},
	})
	svc.handleNotificationEvent(ctx, &store.Event{
		Type: "notification.created",
		Data: map[string]any{
			"kind":       "task_failed",
			"title":      "会话未完成",
			"message":    "微信渠道 · 会话未完成",
			"error":      "upstream quota exceeded",
			"agent_id":   "ssh-antigravity",
			"session_id": "sess-wx",
		},
	})
	got = popReplies()
	if len(got) != 1 || strings.Contains(got[0], "13:08") || !strings.Contains(got[0], "会话未完成") || !strings.Contains(got[0], "upstream quota exceeded") || !strings.Contains(got[0], "正在检查... 连接断开") {
		t.Fatalf("scenario D: expected failure notice with error & live delta, got %v", got)
	}

	// E. Same reply text on a NEW message ID + trailing thinking item skipped.
	mu.Lock()
	historyMsgs = []map[string]any{
		{"id": "a-same-old", "role": "assistant", "kind": "message", "text": "在的！"},
	}
	onHistoryRead = nil
	mu.Unlock()
	svc.handleInboundMessage(ctx, InboundMessage{
		Channel:      ChannelWeChat,
		TargetID:     wxUser,
		SenderID:     wxUser,
		MessageID:    "wx-same-5",
		ContextToken: "ctx-tok",
		Text:         "在吗",
	})
	mu.Lock()
	historyMsgs = []map[string]any{
		{"id": "a-same-old", "role": "assistant", "kind": "message", "text": "在的！"},
		{"id": "u-same-new", "role": "user", "kind": "message", "text": "在吗"},
		{"id": "a-same-new", "role": "assistant", "kind": "message", "text": "在的！"},
		{"id": "a-think-new", "role": "assistant", "kind": "thinking", "text": "internal thought should never be sent"},
	}
	mu.Unlock()
	svc.handleNotificationEvent(ctx, &store.Event{
		Type: "notification.created",
		Data: map[string]any{
			"kind":       "task_completed",
			"title":      "会话已完成",
			"agent_id":   "ssh-antigravity",
			"session_id": "sess-wx",
		},
	})
	got = popReplies()
	if len(got) != 1 || got[0] != "在的！" {
		t.Fatalf("scenario E: expected fresh reply with new ID and skipped thinking item, got %v", got)
	}

	// F. Background task.upsert & mismatched command.upsert turn_id MUST NOT consume pending route.
	mu.Lock()
	historyMsgs = staleHistory
	mu.Unlock()
	svc.handleInboundMessage(ctx, InboundMessage{
		Channel:      ChannelWeChat,
		TargetID:     wxUser,
		SenderID:     wxUser,
		MessageID:    "wx-cmd-6",
		ContextToken: "ctx-tok",
		Text:         "执行真正的任务",
	})
	mu.Lock()
	activeCmdID := lastCmdID
	mu.Unlock()
	// 1) Background task completion must not consume route.
	svc.handleNotificationEvent(ctx, &store.Event{
		Type: "notification.created",
		Data: map[string]any{
			"kind":       "task_completed",
			"title":      "任务已完成",
			"source":     "task.upsert",
			"agent_id":   "ssh-antigravity",
			"session_id": "sess-wx",
		},
	})
	// 2) Previous command receipt must not consume route.
	svc.handleNotificationEvent(ctx, &store.Event{
		Type: "notification.created",
		Data: map[string]any{
			"kind":       "task_completed",
			"title":      "会话已完成",
			"source":     "command.upsert",
			"turn_id":    "im-earlier-cmd",
			"agent_id":   "ssh-antigravity",
			"session_id": "sess-wx",
		},
	})
	if early := popReplies(); len(early) != 0 {
		t.Fatalf("scenario F: expected 0 replies for unrelated task/command receipts, got %v", early)
	}
	// 3) Matching command completion consumes route and forwards fresh reply!
	mu.Lock()
	historyMsgs = append(append([]map[string]any{}, staleHistory...),
		map[string]any{"id": "u-cmd-6", "role": "user", "kind": "message", "text": "执行真正的任务"},
		map[string]any{"id": "a-cmd-6", "role": "assistant", "kind": "message", "text": "真正的任务已完成！"},
	)
	mu.Unlock()
	svc.handleNotificationEvent(ctx, &store.Event{
		Type: "notification.created",
		Data: map[string]any{
			"kind":       "task_completed",
			"title":      "会话已完成",
			"source":     "command.upsert",
			"turn_id":    activeCmdID,
			"agent_id":   "ssh-antigravity",
			"session_id": "sess-wx",
		},
	})
	got = popReplies()
	if len(got) != 1 || got[0] != "真正的任务已完成！" {
		t.Fatalf("scenario F: expected reply after matching command completion, got %v", got)
	}
}

func TestWeChatVideoThresholdFallbackAndLargeFileSupport(t *testing.T) {
	// Verify default production thresholds before overriding for fast in-memory tests.
	if maxImageBytes != 20<<20 || maxVideoInlineBytes != 20<<20 || maxFileBytes != 100<<20 {
		t.Fatalf("unexpected default limits: img=%d videoInline=%d file=%d", maxImageBytes, maxVideoInlineBytes, maxFileBytes)
	}
	prevVideoLimit, prevFileLimit := maxVideoInlineBytes, maxFileBytes
	maxVideoInlineBytes = 64 * 1024 // 64 KiB for fast unit test
	maxFileBytes = 256 * 1024       // 256 KiB for fast unit test
	defer func() {
		maxVideoInlineBytes = prevVideoLimit
		maxFileBytes = prevFileLimit
	}()

	var mu sync.Mutex
	var uploadMediaTypes []int
	var sentItems []WeChatMessageItem
	var failNextVideoSend bool

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ilink/bot/getuploadurl":
			var body struct {
				MediaType int `json:"media_type"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			uploadMediaTypes = append(uploadMediaTypes, body.MediaType)
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{
				"ret":             0,
				"upload_full_url": srv.URL + "/cdn/upload",
			})
		case "/cdn/upload":
			_, _ = io.ReadAll(r.Body)
			w.Header().Set("x-encrypted-param", "enc-param-video-test")
			w.WriteHeader(http.StatusOK)
		case "/ilink/bot/sendmessage":
			var body struct {
				Msg struct {
					ItemList []WeChatMessageItem `json:"item_list"`
				} `json:"msg"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			if failNextVideoSend && len(body.Msg.ItemList) == 1 && body.Msg.ItemList[0].Type == wechatItemTypeVideo {
				failNextVideoSend = false
				mu.Unlock()
				writeJSON(w, http.StatusOK, map[string]any{"ret": -1, "errmsg": "video_item unsupported"})
				return
			}
			sentItems = append(sentItems, body.Msg.ItemList...)
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"ret": 0})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc := NewService(Options{
		Store:      openTestStore(t),
		HTTPClient: srv.Client(),
		Context:    ctx,
	})
	defer svc.Close(context.Background())

	enabled := true
	baseURL := srv.URL
	tok := "wx-token"
	userID := "wx-user-video"
	_ = svc.UpdateWeChatConfig(ctx, WeChatConfigUpdate{
		Enabled:       &enabled,
		BaseURL:       &baseURL,
		CDNBaseURL:    &baseURL,
		BotToken:      &tok,
		DefaultUserID: &userID,
	})
	svc.mu.Lock()
	svc.wechatContexts[userID] = WeChatContextRecord{UserID: userID, ContextToken: "ctx-tok-video", UpdatedAt: nowISO()}
	svc.mu.Unlock()

	tmp := t.TempDir()
	smallMP4 := filepath.Join(tmp, "small.mp4")
	largeMP4 := filepath.Join(tmp, "large.mp4")
	oversizedMP4 := filepath.Join(tmp, "too-big.mp4")
	if err := os.WriteFile(smallMP4, bytes.Repeat([]byte("a"), 16*1024), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(largeMP4, bytes.Repeat([]byte("b"), 128*1024), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oversizedMP4, bytes.Repeat([]byte("c"), 300*1024), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Compact MP4 (<= threshold) via send_video -> native WeChat video_item (media_type=2, item_type=5).
	resSmallAny, err := svc.InvokeCapability(ctx, "send_video", map[string]any{
		"file_path": smallMP4,
		"channel":   ChannelWeChat,
	})
	if err != nil {
		t.Fatalf("small send_video failed: %v", err)
	}
	resSmall := resSmallAny.(*SendResult)
	if !resSmall.OK || resSmall.Kind != SendKindVideo {
		t.Fatalf("expected small video kind=%q, got %+v", SendKindVideo, resSmall)
	}

	// 2. Large MP4 (> 20 MiB threshold, <= 100 MiB file limit) via send_video -> automatically falls back to file!
	resLargeAny, err := svc.InvokeCapability(ctx, "send_video", map[string]any{
		"file_path": largeMP4,
		"channel":   ChannelWeChat,
	})
	if err != nil {
		t.Fatalf("large send_video auto-fallback failed: %v", err)
	}
	resLarge := resLargeAny.(*SendResult)
	if !resLarge.OK || resLarge.Kind != SendKindFile || !strings.Contains(resLarge.Hint, "文件") {
		t.Fatalf("expected large video to auto-fallback to file with hint, got %+v", resLarge)
	}

	// 3. Large MP4 via send_file directly -> succeeds as file without 20 MiB rejection!
	resFileAny, err := svc.InvokeCapability(ctx, "send_file", map[string]any{
		"file_path": largeMP4,
		"channel":   ChannelWeChat,
	})
	if err != nil {
		t.Fatalf("large send_file failed: %v", err)
	}
	resFile := resFileAny.(*SendResult)
	if !resFile.OK || resFile.Kind != SendKindFile {
		t.Fatalf("expected large send_file ok, got %+v", resFile)
	}

	// 4. Compact MP4 via SendKindAuto when WeChat rejects video_item -> falls back to file_item without duplicating caption!
	mu.Lock()
	failNextVideoSend = true
	mu.Unlock()
	resFallback, err := svc.Send(ctx, SendRequest{
		Channel:  ChannelWeChat,
		Kind:     SendKindAuto,
		FilePath: smallMP4,
		Caption:  "测试降级文案",
	})
	if err != nil || !resFallback.OK {
		t.Fatalf("expected video_item failure to fall back cleanly to file_item, got res=%+v err=%v", resFallback, err)
	}

	// 5. File exceeding maxFileBytes still returns ErrInvalid.
	if _, err := svc.InvokeCapability(ctx, "send_file", map[string]any{
		"file_path": oversizedMP4,
		"channel":   ChannelWeChat,
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for file > maxFileBytes, got %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	// Verify upload media types:
	// [0] smallMP4 -> video(2)
	// [1] largeMP4 via send_video -> file(3)
	// [2] largeMP4 via send_file -> file(3)
	// [3] fallback attempt 1 -> video(2), [4] fallback retry -> file(3)
	wantMedia := []int{wechatMediaTypeVideo, wechatMediaTypeFile, wechatMediaTypeFile, wechatMediaTypeVideo, wechatMediaTypeFile}
	if len(uploadMediaTypes) != len(wantMedia) {
		t.Fatalf("upload media types = %v, want %v", uploadMediaTypes, wantMedia)
	}
	for i, w := range wantMedia {
		if uploadMediaTypes[i] != w {
			t.Fatalf("uploadMediaTypes[%d] = %d, want %d (all=%v)", i, uploadMediaTypes[i], w, uploadMediaTypes)
		}
	}
	// Verify caption was sent only ONCE during fallback (item list: video, file, file, text("测试降级文案"), file).
	textCount := 0
	videoCount := 0
	fileCount := 0
	for _, it := range sentItems {
		switch it.Type {
		case wechatItemTypeText:
			textCount++
		case wechatItemTypeVideo:
			videoCount++
			if it.VideoItem == nil || it.VideoItem.VideoSize <= 0 {
				t.Fatalf("expected valid video_item with video_size, got %+v", it)
			}
		case wechatItemTypeFile:
			fileCount++
		}
	}
	if textCount != 1 || videoCount != 1 || fileCount != 3 {
		t.Fatalf("unexpected sent item counts: text=%d video=%d file=%d", textCount, videoCount, fileCount)
	}
}

func TestTelegramVideoThresholdAutoFallback(t *testing.T) {
	prevVideoLimit, prevFileLimit := maxVideoInlineBytes, maxFileBytes
	maxVideoInlineBytes = 32 * 1024
	maxFileBytes = 128 * 1024
	defer func() {
		maxVideoInlineBytes = prevVideoLimit
		maxFileBytes = prevFileLimit
	}()

	var mu sync.Mutex
	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		method := filepath.Base(r.URL.Path)
		if strings.HasPrefix(method, "send") {
			mu.Lock()
			methods = append(methods, method)
			mu.Unlock()
		}
		if method == "getUpdates" {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": []any{}})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"message_id": 1}})
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc := NewService(Options{Store: openTestStore(t), HTTPClient: srv.Client(), Context: ctx})
	defer svc.Close(context.Background())

	enabled := true
	apiBase := srv.URL
	tok := "tg-secret"
	chatID := "555"
	_ = svc.UpdateTelegramConfig(ctx, TelegramConfigUpdate{Enabled: &enabled, APIBaseURL: &apiBase, BotToken: &tok, DefaultChatID: &chatID})

	tmp := t.TempDir()
	smallMP4 := filepath.Join(tmp, "clip.mp4")
	largeMP4 := filepath.Join(tmp, "big.mp4")
	_ = os.WriteFile(smallMP4, bytes.Repeat([]byte("a"), 8*1024), 0o644)
	_ = os.WriteFile(largeMP4, bytes.Repeat([]byte("b"), 64*1024), 0o644)

	res1, err := svc.Send(ctx, SendRequest{Channel: ChannelTelegram, Kind: SendKindAuto, FilePath: smallMP4})
	if err != nil || !res1.OK || res1.Kind != SendKindVideo {
		t.Fatalf("small telegram video: res=%+v err=%v", res1, err)
	}
	res2, err := svc.Send(ctx, SendRequest{Channel: ChannelTelegram, Kind: SendKindAuto, FilePath: largeMP4})
	if err != nil || !res2.OK || res2.Kind != SendKindFile {
		t.Fatalf("large telegram video fallback: res=%+v err=%v", res2, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(methods) != 2 || methods[0] != "sendVideo" || methods[1] != "sendDocument" {
		t.Fatalf("unexpected telegram methods: %v", methods)
	}
}

func TestBotBindingAndSlashNewSessionFlow(t *testing.T) {
	var (
		mu            sync.Mutex
		replies       []string
		submittedCmds []map[string]any
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"id": 1, "is_bot": true, "username": "bot_bind_test"}})
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			if txt, ok := body["text"].(string); ok {
				replies = append(replies, txt)
			}
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"message_id": 1}})
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": []any{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	st := openTestStore(t)
	attDir := t.TempDir()
	wsOps := filepath.Join(t.TempDir(), "opscore")
	wsVideo := filepath.Join(t.TempDir(), "video")
	botDisp := &stubBotDispatcher{
		bots: []BotInfo{
			{ID: "bot-ops", Slug: "opscore", Name: "OpsCore 研发", Description: "运维平台开发", Workspace: wsOps},
			{ID: "bot-video", Slug: "video", Name: "视频制作师", Description: "2K 宣传片制作", Workspace: wsVideo},
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc := NewService(Options{
		Store:          st,
		AttachmentsDir: attDir,
		HTTPClient:     srv.Client(),
		BotDispatcher:  botDisp,
		Context:        ctx,
		SessionSubmit: func(_ context.Context, payload map[string]any) (map[string]any, error) {
			mu.Lock()
			submittedCmds = append(submittedCmds, payload)
			mu.Unlock()
			return map[string]any{"state": "accepted"}, nil
		},
	})
	defer svc.Close(context.Background())

	enabled := true
	apiBase := srv.URL
	tok := "tg-bot-bind"
	chatID := "888"
	_ = svc.UpdateTelegramConfig(ctx, TelegramConfigUpdate{Enabled: &enabled, APIBaseURL: &apiBase, BotToken: &tok, DefaultChatID: &chatID})

	sendMsg := func(id, txt string, atts ...InboundAttachment) string {
		mu.Lock()
		prevLen := len(replies)
		mu.Unlock()
		svc.handleInboundMessage(ctx, InboundMessage{
			Channel: ChannelTelegram, TargetID: chatID, SenderID: chatID, MessageID: id, Text: txt, Attachments: atts,
		})
		mu.Lock()
		defer mu.Unlock()
		if len(replies) == prevLen {
			return ""
		}
		return replies[len(replies)-1]
	}

	// 1. Verify GET /bots and HTTP PUT /bindings with bot_id (no session_key yet).
	botsRec := httptest.NewRecorder()
	svc.ServeExtension(botsRec, httptest.NewRequest(http.MethodGet, "/api/v1/ext/im-bridge/bots", nil), "/bots")
	if botsRec.Code != http.StatusOK || !strings.Contains(botsRec.Body.String(), "bot-ops") {
		t.Fatalf("GET /bots status=%d body=%s", botsRec.Code, botsRec.Body.String())
	}

	bindRec := httptest.NewRecorder()
	bindReq := httptest.NewRequest(http.MethodPut, "/api/v1/ext/im-bridge/bindings", strings.NewReader(`{"channel":"telegram","target_id":"888","bot_id":"bot-ops"}`))
	svc.ServeExtension(bindRec, bindReq, "/bindings")
	if bindRec.Code != http.StatusOK {
		t.Fatalf("PUT /bindings bot_id status=%d body=%s", bindRec.Code, bindRec.Body.String())
	}
	var createdBinding ChatBinding
	if err := json.Unmarshal(bindRec.Body.Bytes(), &createdBinding); err != nil {
		t.Fatal(err)
	}
	if createdBinding.BotID != "bot-ops" || createdBinding.BotName != "OpsCore 研发" || createdBinding.SessionKey != "" {
		t.Fatalf("unexpected bot binding: %+v", createdBinding)
	}

	// 2. /status shows bound Bot + awaiting fresh session.
	stOut := sendMsg("m1", "/status")
	if !strings.Contains(stOut, "OpsCore 研发") || !strings.Contains(stOut, "待新建") {
		t.Fatalf("unexpected /status for fresh bot binding: %s", stOut)
	}

	// 3. First normal message auto-spawns sess-bot-1 under bot-ops and binds it!
	firstOut := sendMsg("m2", "排查今天报警规则报错")
	if !strings.Contains(firstOut, "开启新会话") {
		t.Fatalf("expected new-session ack on first turn, got: %s", firstOut)
	}
	if got := svc.resolveBoundSessionKey(ChannelTelegram, chatID); got != "antigravity::sess-bot-1" {
		t.Fatalf("after first message active session = %q, want antigravity::sess-bot-1", got)
	}

	// 4. Follow-up message continues in the SAME session (sess-bot-1) via SessionSubmit (does NOT spawn a new session!).
	_ = sendMsg("m3", "顺便看一下数据库迁移脚本")
	mu.Lock()
	cmdCount := len(submittedCmds)
	lastCmdSess := ""
	if cmdCount > 0 {
		lastCmdSess, _ = submittedCmds[cmdCount-1]["session_id"].(string)
	}
	mu.Unlock()
	if cmdCount != 1 || lastCmdSess != "sess-bot-1" {
		t.Fatalf("expected follow-up to route into sess-bot-1, got cmds=%+v", submittedCmds)
	}

	// 5. Bare /new clears active session while preserving bot-ops binding.
	newOut := sendMsg("m4", "/new")
	if !strings.Contains(newOut, "OpsCore 研发") || !strings.Contains(newOut, "准备好新会话") {
		t.Fatalf("unexpected bare /new reply: %s", newOut)
	}
	if got := svc.resolveBoundSessionKey(ChannelTelegram, chatID); got != "" {
		t.Fatalf("expected empty active session right after /new, got %q", got)
	}

	// 6. Next message with an attachment spawns sess-bot-2 and forwards attachment_ids!
	pngBytes, _ := EncodeQRPNG("https://example.com/bug", 128)
	_ = sendMsg("m5", "分析这张报错截图", InboundAttachment{
		FileName: "err.png", MediaType: "image/png", Data: pngBytes,
	})
	if got := svc.resolveBoundSessionKey(ChannelTelegram, chatID); got != "antigravity::sess-bot-2" {
		t.Fatalf("after /new + message active session = %q, want antigravity::sess-bot-2", got)
	}
	botDisp.mu.Lock()
	if len(botDisp.requests) != 2 || len(botDisp.requests[1].AttachmentIDs) != 1 {
		t.Fatalf("expected 2 bot dispatches with 1 attachment on second, got %+v", botDisp.requests)
	}
	botDisp.mu.Unlock()

	// 7. Inline `/new <prompt>` immediately spawns sess-bot-3 in one step!
	inlineNewOut := sendMsg("m6", "/new 重写 CI 构建脚本")
	if !strings.Contains(inlineNewOut, "新建会话") {
		t.Fatalf("unexpected inline /new reply: %s", inlineNewOut)
	}
	if got := svc.resolveBoundSessionKey(ChannelTelegram, chatID); got != "antigravity::sess-bot-3" {
		t.Fatalf("after inline /new active session = %q, want antigravity::sess-bot-3", got)
	}

	// 8. HTTP POST /bindings/reset resets active session back to empty while keeping bot-ops.
	resetRec := httptest.NewRecorder()
	resetReq := httptest.NewRequest(http.MethodPost, "/api/v1/ext/im-bridge/bindings/reset", strings.NewReader(`{"key":"telegram:888"}`))
	svc.ServeExtension(resetRec, resetReq, "/bindings/reset")
	if resetRec.Code != http.StatusOK {
		t.Fatalf("POST /bindings/reset status=%d body=%s", resetRec.Code, resetRec.Body.String())
	}
	if got := svc.resolveBoundSessionKey(ChannelTelegram, chatID); got != "" {
		t.Fatalf("expected empty active session after HTTP reset, got %q", got)
	}

	// 9. /bots + /bind 2 switches chat to bot-video, and DefaultBotID handles unbound chats!
	botsListOut := sendMsg("m7", "/bots")
	if !strings.Contains(botsListOut, "1. OpsCore 研发") || !strings.Contains(botsListOut, "★") {
		t.Fatalf("expected current bot starred in /bots, got: %s", botsListOut)
	}
	bindTwoOut := sendMsg("m8", "/bind 2")
	if !strings.Contains(bindTwoOut, "视频制作师") {
		t.Fatalf("expected /bind 2 to bind 视频制作师, got: %s", bindTwoOut)
	}
	if b, ok := svc.getChatBinding(ChannelTelegram, chatID); !ok || b.BotID != "bot-video" || b.SessionKey != "" {
		t.Fatalf("unexpected binding after /bind 2: %+v", b)
	}

	// 10. Unbound second chat (explicitly allowlisted) uses Settings.DefaultBotID automatically on first message!
	_ = svc.UpdateTelegramConfig(ctx, TelegramConfigUpdate{AllowedChatIDs: []string{"888", "999"}})
	svc.UpdateSettings(Settings{DefaultBotID: "bot-ops"})
	svc.handleInboundMessage(ctx, InboundMessage{
		Channel: ChannelTelegram, TargetID: "999", SenderID: "999", MessageID: "m9", Text: "新窗口首条消息",
	})
	if b, ok := svc.getChatBinding(ChannelTelegram, "999"); !ok || b.BotID != "bot-ops" || b.SessionKey != "antigravity::sess-bot-4" {
		t.Fatalf("expected DefaultBotID auto-bind & spawn for chat 999, got ok=%v binding=%+v", ok, b)
	}
}

func TestWeChatMediaAndTextCoalesceAndAutoEnqueueFallback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := openTestStore(t)
	attDir := t.TempDir()

	var mu sync.Mutex
	var sentWeChatTexts []string
	var submittedCmds []map[string]any
	failNextSendAsLoading := false

	wechatSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ilink/bot/sendmessage":
			var body struct {
				Msg struct {
					ItemList []struct {
						TextItem *struct {
							Text string `json:"text"`
						} `json:"text_item"`
					} `json:"item_list"`
				} `json:"msg"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			for _, it := range body.Msg.ItemList {
				if it.TextItem != nil && it.TextItem.Text != "" {
					mu.Lock()
					sentWeChatTexts = append(sentWeChatTexts, it.TextItem.Text)
					mu.Unlock()
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ret": 0})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ret": 0})
		}
	}))
	defer wechatSrv.Close()

	svc := NewService(Options{
		Store:          st,
		AttachmentsDir: attDir,
		HTTPClient:     wechatSrv.Client(),
		Context:        ctx,
		SessionSubmit: func(_ context.Context, payload map[string]any) (map[string]any, error) {
			mu.Lock()
			defer mu.Unlock()
			copied := map[string]any{}
			for k, v := range payload {
				copied[k] = v
			}
			submittedCmds = append(submittedCmds, copied)
			if failNextSendAsLoading && payload["action"] == "send" {
				failNextSendAsLoading = false
				return nil, fmt.Errorf("Native session binding unavailable: rpc error: code = FailedPrecondition desc = daemon command was rejected before a confirmed receipt: Session 71228969-f28f-42f7-b3de-6f5f57363c61 is already being loaded")
			}
			return map[string]any{"id": payload["id"]}, nil
		},
	})
	svc.mu.Lock()
	svc.mediaCoalesceWindow = 80 * time.Millisecond
	svc.mediaCoalesceMaxHold = 250 * time.Millisecond
	svc.mu.Unlock()
	defer svc.Close(context.Background())

	// Configure WeChat channel directly without starting background long-poll loop.
	svc.mu.Lock()
	svc.config.WeChat.Enabled = true
	svc.config.WeChat.BaseURL = wechatSrv.URL
	svc.config.WeChat.CDNBaseURL = wechatSrv.URL
	svc.config.WeChat.BotID = "wx-bot"
	svc.bindings[targetKey(ChannelWeChat, "wx-user-1")] = ChatBinding{
		Key:        targetKey(ChannelWeChat, "wx-user-1"),
		Channel:    ChannelWeChat,
		TargetID:   "wx-user-1",
		SessionKey: "ssh-antigravity-1::71228969-f28f-42f7-b3de-6f5f57363c61",
	}
	svc.mu.Unlock()
	_ = svc.storage.SetSecrets(ctx, PluginID, map[string]string{secretKeyWeChatToken: "wx-tok"})

	imgBytes, _ := EncodeQRPNG("https://example.com/stock", 128)

	// 1. Image followed immediately by text -> merged into ONE multimodal SessionSubmit!
	svc.handleInboundMessage(ctx, InboundMessage{
		Channel:      ChannelWeChat,
		TargetID:     "wx-user-1",
		SenderID:     "wx-user-1",
		MessageID:    "wx-img-1",
		ContextToken: "ctx-img-1",
		Attachments: []InboundAttachment{
			{FileName: "shot1.png", MediaType: "image/png", Data: imgBytes},
		},
	})
	mu.Lock()
	if len(submittedCmds) != 0 {
		t.Fatalf("expected image-only message to wait briefly for caption, got %d submits", len(submittedCmds))
	}
	mu.Unlock()

	svc.handleInboundMessage(ctx, InboundMessage{
		Channel:      ChannelWeChat,
		TargetID:     "wx-user-1",
		SenderID:     "wx-user-1",
		MessageID:    "wx-txt-1",
		ContextToken: "ctx-txt-1",
		Text:         "这个自选推送有时候会在昨天的消息上继续更新，改成跨日强制发送新消息吧",
	})

	mu.Lock()
	if len(submittedCmds) != 1 {
		t.Fatalf("expected image+text to merge into 1 submit, got %d: %+v", len(submittedCmds), submittedCmds)
	}
	firstCmd := submittedCmds[0]
	atts1, _ := firstCmd["attachment_ids"].([]any)
	mu.Unlock()
	if firstCmd["action"] != "send" || firstCmd["text"] != "这个自选推送有时候会在昨天的消息上继续更新，改成跨日强制发送新消息吧" || len(atts1) != 1 {
		t.Fatalf("unexpected merged command: %+v", firstCmd)
	}
	svc.mu.Lock()
	route1 := svc.pendingReplies["ssh-antigravity-1::71228969-f28f-42f7-b3de-6f5f57363c61"]
	svc.mu.Unlock()
	if route1.ContextToken != "ctx-txt-1" {
		t.Fatalf("expected latest ContextToken ctx-txt-1, got %q", route1.ContextToken)
	}

	// 2. Two back-to-back images followed by text -> merged into ONE submit with 2 attachments!
	svc.handleInboundMessage(ctx, InboundMessage{
		Channel: ChannelWeChat, TargetID: "wx-user-1", SenderID: "wx-user-1", MessageID: "wx-img-2a", ContextToken: "ctx-2a",
		Attachments: []InboundAttachment{{FileName: "a.png", MediaType: "image/png", Data: imgBytes}},
	})
	svc.handleInboundMessage(ctx, InboundMessage{
		Channel: ChannelWeChat, TargetID: "wx-user-1", SenderID: "wx-user-1", MessageID: "wx-img-2b", ContextToken: "ctx-2b",
		Attachments: []InboundAttachment{{FileName: "b.png", MediaType: "image/png", Data: imgBytes}},
	})
	svc.handleInboundMessage(ctx, InboundMessage{
		Channel: ChannelWeChat, TargetID: "wx-user-1", SenderID: "wx-user-1", MessageID: "wx-txt-2", ContextToken: "ctx-2c",
		Text: "对比一下这两张截图",
	})

	mu.Lock()
	if len(submittedCmds) != 2 {
		t.Fatalf("expected 2 total submits after multi-image merge, got %d", len(submittedCmds))
	}
	secondCmd := submittedCmds[1]
	atts2, _ := secondCmd["attachment_ids"].([]any)
	mu.Unlock()
	if secondCmd["text"] != "对比一下这两张截图" || len(atts2) != 2 {
		t.Fatalf("expected 2 merged attachments with text, got %+v", secondCmd)
	}

	// 3. Standalone image with NO follow-up text -> flushes automatically after coalesce window!
	svc.handleInboundMessage(ctx, InboundMessage{
		Channel: ChannelWeChat, TargetID: "wx-user-1", SenderID: "wx-user-1", MessageID: "wx-img-solo", ContextToken: "ctx-solo",
		Attachments: []InboundAttachment{{FileName: "solo.png", MediaType: "image/png", Data: imgBytes}},
	})
	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(submittedCmds)
		mu.Unlock()
		if n >= 3 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	if len(submittedCmds) != 3 {
		t.Fatalf("expected standalone image to flush after timeout, got %d submits", len(submittedCmds))
	}
	thirdCmd := submittedCmds[2]
	atts3, _ := thirdCmd["attachment_ids"].([]any)
	mu.Unlock()
	if !strings.Contains(fmt.Sprint(thirdCmd["text"]), "图片/文件附件") || len(atts3) != 1 {
		t.Fatalf("unexpected solo image submit: %+v", thirdCmd)
	}

	// 4. Follow-up message hitting "already being loaded" on send -> automatically falls back to enqueue!
	mu.Lock()
	failNextSendAsLoading = true
	prevWeChatCount := len(sentWeChatTexts)
	mu.Unlock()

	svc.handleInboundMessage(ctx, InboundMessage{
		Channel: ChannelWeChat, TargetID: "wx-user-1", SenderID: "wx-user-1", MessageID: "wx-txt-loading", ContextToken: "ctx-loading",
		Text: "再帮我顺手加上单元测试",
	})

	mu.Lock()
	defer mu.Unlock()
	if len(submittedCmds) != 5 {
		t.Fatalf("expected failed send + fallback enqueue (5 total submits), got %d: %+v", len(submittedCmds), submittedCmds)
	}
	failedSend := submittedCmds[3]
	enqueuedCmd := submittedCmds[4]
	if failedSend["action"] != "send" || enqueuedCmd["action"] != "enqueue" {
		t.Fatalf("expected send -> enqueue fallback, got %v -> %v", failedSend["action"], enqueuedCmd["action"])
	}
	if enqueuedCmd["text"] != "再帮我顺手加上单元测试" {
		t.Fatalf("unexpected enqueued text: %+v", enqueuedCmd)
	}
	if len(sentWeChatTexts) != prevWeChatCount+1 || !strings.Contains(sentWeChatTexts[len(sentWeChatTexts)-1], "加入排队") {
		t.Fatalf("expected friendly queued ack in WeChat, got replies=%v", sentWeChatTexts)
	}
	svc.mu.Lock()
	routeAfterQueue := svc.pendingReplies["ssh-antigravity-1::71228969-f28f-42f7-b3de-6f5f57363c61"]
	svc.mu.Unlock()
	if !strings.HasPrefix(routeAfterQueue.CommandID, "im-q-") {
		t.Fatalf("expected pending reply route bound to queued command id, got %+v", routeAfterQueue)
	}
}

func TestSend_ProactiveNotificationRespectsGlobalAndChannelMutes(t *testing.T) {
	var mu sync.Mutex
	var tgTexts []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			time.Sleep(80 * time.Millisecond)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": []any{}})
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if txt, ok := body["text"].(string); ok {
				mu.Lock()
				tgTexts = append(tgTexts, txt)
				mu.Unlock()
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"message_id": 1}})
		default:
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		}
	}))
	defer srv.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "imbridge-proactive-gate.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	svc := NewService(Options{
		Store:      st,
		HTTPClient: srv.Client(),
		Context:    ctx,
	})
	defer svc.Close(context.Background())

	tgEnabled := true
	tgToken := "123456:TEST_TOKEN"
	tgChat := "998877"
	tgBase := srv.URL
	tgMuted := false
	if err := svc.UpdateTelegramConfig(ctx, TelegramConfigUpdate{
		Enabled:           &tgEnabled,
		APIBaseURL:        &tgBase,
		BotToken:          &tgToken,
		DefaultChatID:     &tgChat,
		MuteNotifications: &tgMuted,
	}); err != nil {
		t.Fatalf("UpdateTelegramConfig: %v", err)
	}

	// 1. Global Notifications.Enabled = false -> ProactiveNotification send MUST fail with ErrNotificationsDisabled.
	off := false
	svc.UpdateSettings(Settings{
		DefaultPushChannel: ChannelTelegram,
		Notifications: NotificationPolicy{
			Enabled:          &off,
			ForwardApprovals: true,
		},
	})
	if _, err := svc.Send(ctx, SendRequest{
		Kind:                  SendKindText,
		Text:                  "【识海 L3 预审提醒】不应发出",
		ProactiveNotification: true,
	}); !errors.Is(err, ErrNotificationsDisabled) {
		t.Fatalf("expected ErrNotificationsDisabled when global notifications are off, got %v", err)
	}

	// Explicit non-proactive send STILL works when global notifications are off.
	if res, err := svc.Send(ctx, SendRequest{
		Kind: SendKindText,
		Text: "用户显式手动转发测试",
	}); err != nil || !res.OK {
		t.Fatalf("expected explicit Send to succeed when proactive notifications are off, got res=%+v err=%v", res, err)
	}

	// 2. Global Notifications.Enabled = true, but Telegram MuteNotifications = true -> ProactiveNotification MUST be blocked.
	on := true
	svc.UpdateSettings(Settings{
		DefaultPushChannel: ChannelTelegram,
		Notifications: NotificationPolicy{
			Enabled:          &on,
			ForwardApprovals: true,
		},
	})
	tgMuted = true
	if err := svc.UpdateTelegramConfig(ctx, TelegramConfigUpdate{
		MuteNotifications: &tgMuted,
	}); err != nil {
		t.Fatalf("mute telegram: %v", err)
	}
	if _, err := svc.Send(ctx, SendRequest{
		Channel:               ChannelTelegram,
		Kind:                  SendKindText,
		Text:                  "【识海 L3 预审提醒】静音不应发出",
		ProactiveNotification: true,
	}); !errors.Is(err, ErrNotificationsDisabled) {
		t.Fatalf("expected ErrNotificationsDisabled when telegram MuteNotifications=true, got %v", err)
	}

	// 3. Unmuting Telegram allows ProactiveNotification through.
	tgMuted = false
	if err := svc.UpdateTelegramConfig(ctx, TelegramConfigUpdate{
		MuteNotifications: &tgMuted,
	}); err != nil {
		t.Fatalf("unmute telegram: %v", err)
	}
	if res, err := svc.Send(ctx, SendRequest{
		Kind:                  SendKindText,
		Text:                  "【识海 L3 预审提醒】允许发出",
		ProactiveNotification: true,
	}); err != nil || !res.OK {
		t.Fatalf("expected proactive send to succeed once unmuted, got res=%+v err=%v", res, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(tgTexts) != 2 || tgTexts[0] != "用户显式手动转发测试" || tgTexts[1] != "【识海 L3 预审提醒】允许发出" {
		t.Fatalf("unexpected telegram delivered texts: %v", tgTexts)
	}
}

func TestSenderAllowlistSecureByDefaultAndGroupPrivilegedGuard(t *testing.T) {
	var (
		mu            sync.Mutex
		tgReplies     []string
		submittedCmds []map[string]any
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			var body struct {
				Text string `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			tgReplies = append(tgReplies, body.Text)
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"message_id": 1}})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": []any{}})
	}))
	defer srv.Close()

	st := openTestStore(t)
	_ = st.SetPreference(context.Background(), `approval:["codex","sess-sec","ap-99"]`, map[string]any{
		"id": "ap-99", "agent_id": "codex", "session_id": "sess-sec",
		"state": "pending", "title": "危险操作", "detail": "rm -rf /tmp/test",
	}, true)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc := NewService(Options{
		Store:      st,
		HTTPClient: srv.Client(),
		Context:    ctx,
		SessionSubmit: func(_ context.Context, payload map[string]any) (map[string]any, error) {
			mu.Lock()
			submittedCmds = append(submittedCmds, payload)
			mu.Unlock()
			return map[string]any{"state": "accepted"}, nil
		},
	})
	defer svc.Close(context.Background())

	// 1. WeChat with empty AllowedUsers: only QR-logged-in DefaultUserID is allowed; stranger is blocked without hijacking DefaultUserID.
	enabled := true
	wxSelf := "owner@im.wechat"
	_ = svc.UpdateWeChatConfig(ctx, WeChatConfigUpdate{Enabled: &enabled, DefaultUserID: &wxSelf})
	svc.mu.Lock()
	if !svc.isSenderAllowedLocked(InboundMessage{Channel: ChannelWeChat, TargetID: wxSelf, SenderID: wxSelf}) {
		svc.mu.Unlock()
		t.Fatalf("expected WeChat DefaultUserID to be allowed when AllowedUsers is empty")
	}
	if svc.isSenderAllowedLocked(InboundMessage{Channel: ChannelWeChat, TargetID: "stranger@im.wechat", SenderID: "stranger@im.wechat"}) {
		svc.mu.Unlock()
		t.Fatalf("expected WeChat stranger to be denied when AllowedUsers is empty")
	}
	svc.mu.Unlock()

	// 2. Telegram with empty AllowedChatIDs: unknown direct chat & group chat are blocked; DefaultChatID is allowed.
	apiBase := srv.URL
	tok := "tg-sec"
	ownerChat := "1001"
	_ = svc.UpdateTelegramConfig(ctx, TelegramConfigUpdate{Enabled: &enabled, APIBaseURL: &apiBase, BotToken: &tok, DefaultChatID: &ownerChat})
	svc.handleInboundMessage(ctx, InboundMessage{
		Channel: ChannelTelegram, TargetID: "99999", SenderID: "99999", MessageID: "sec-1", Text: "/ok ap-99",
	})
	mu.Lock()
	if len(submittedCmds) != 0 {
		mu.Unlock()
		t.Fatalf("stranger was allowed to execute /ok when AllowedChatIDs was empty: %+v", submittedCmds)
	}
	mu.Unlock()

	// 3. Whitelisting a group chat ID allows normal /status in the group,
	// but MUST block high-risk /ok and /get unless SenderID is personally in AllowedChatIDs.
	_ = svc.UpdateTelegramConfig(ctx, TelegramConfigUpdate{AllowedChatIDs: []string{"-100500"}})
	svc.handleInboundMessage(ctx, InboundMessage{
		Channel: ChannelTelegram, TargetID: "-100500", SenderID: "member-42", ChatType: "group", MessageID: "grp-1", Text: "/status",
	})
	svc.handleInboundMessage(ctx, InboundMessage{
		Channel: ChannelTelegram, TargetID: "-100500", SenderID: "member-42", ChatType: "group", MessageID: "grp-2", Text: "/ok ap-99",
	})
	svc.handleInboundMessage(ctx, InboundMessage{
		Channel: ChannelTelegram, TargetID: "-100500", SenderID: "member-42", ChatType: "group", MessageID: "grp-3", Text: "/get README.md",
	})
	mu.Lock()
	if len(submittedCmds) != 0 {
		mu.Unlock()
		t.Fatalf("group member without personal allowlist entry executed privileged command: %+v", submittedCmds)
	}
	sawDenied := false
	for _, r := range tgReplies {
		if strings.Contains(r, "安全限制") {
			sawDenied = true
			break
		}
	}
	mu.Unlock()
	if !sawDenied {
		t.Fatalf("expected security restriction reply for group /ok and /get, got %v", tgReplies)
	}

	// 4. Adding SenderID personally to AllowedChatIDs authorizes /ok in the group.
	_ = svc.UpdateTelegramConfig(ctx, TelegramConfigUpdate{AllowedChatIDs: []string{"-100500", "member-42"}})
	svc.handleInboundMessage(ctx, InboundMessage{
		Channel: ChannelTelegram, TargetID: "-100500", SenderID: "member-42", ChatType: "group", MessageID: "grp-4", Text: "/ok ap-99",
	})
	mu.Lock()
	if len(submittedCmds) != 1 || submittedCmds[0]["action"] != "approve" {
		mu.Unlock()
		t.Fatalf("expected personally allowlisted group sender to approve, got %+v", submittedCmds)
	}
	mu.Unlock()
}

func TestPluginDisabledGatesEventsSendAndInbound(t *testing.T) {
	var (
		mu      sync.Mutex
		tgTexts []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			var body struct {
				Text string `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			tgTexts = append(tgTexts, body.Text)
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"message_id": 1}})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": []any{}})
	}))
	defer srv.Close()

	st := openTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc := NewService(Options{
		Store:      st,
		HTTPClient: srv.Client(),
		Context:    ctx,
	})
	defer svc.Close(context.Background())

	enabled := true
	apiBase := srv.URL
	tok := "tg-gate"
	chatID := "5566"
	_ = svc.UpdateTelegramConfig(ctx, TelegramConfigUpdate{Enabled: &enabled, APIBaseURL: &apiBase, BotToken: &tok, DefaultChatID: &chatID})
	on := true
	svc.UpdateSettings(Settings{
		DefaultPushChannel: ChannelTelegram,
		Notifications: NotificationPolicy{
			Enabled:            &on,
			ForwardApprovals:   true,
			ForwardCompletions: true,
			ForwardFailures:    true,
		},
	})

	// Disable plugin via lifecycle hook.
	svc.OnEnabledChanged(ctx, false)

	if pill := svc.StatusPill(ctx); pill.Visible {
		t.Fatalf("expected hidden status pill when plugin disabled, got %+v", pill)
	}
	if _, err := svc.Send(ctx, SendRequest{Channel: ChannelTelegram, Text: "blocked"}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("expected ErrDisabled from Send when plugin disabled, got %v", err)
	}
	if _, err := svc.InvokeCapability(ctx, "send_text", map[string]any{"text": "blocked"}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("expected ErrDisabled from InvokeCapability when plugin disabled, got %v", err)
	}
	rec := httptest.NewRecorder()
	svc.ServeExtension(rec, httptest.NewRequest(http.MethodPost, "/api/v1/ext/im-bridge/send", strings.NewReader(`{"text":"blocked"}`)), "/send")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 from ServeExtension /send when disabled, got %d", rec.Code)
	}

	// Notification events and inbound messages must be completely ignored when disabled.
	svc.handleNotificationEvent(ctx, &store.Event{
		Type: "notification.created",
		Data: map[string]any{
			"kind":       "task_failed",
			"title":      "任务失败",
			"message":    "插件停用时严禁外发",
			"agent_id":   "codex",
			"session_id": "s-disabled",
		},
	})
	svc.handleInboundMessage(ctx, InboundMessage{
		Channel: ChannelTelegram, TargetID: chatID, SenderID: chatID, MessageID: "dis-1", Text: "/status",
	})

	mu.Lock()
	defer mu.Unlock()
	if len(tgTexts) != 0 {
		t.Fatalf("expected zero outbound IM messages while plugin disabled, got %v", tgTexts)
	}
}
