package imbridge

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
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

	svc := NewService(Options{
		Store:      st,
		HTTPClient: srv.Client(),
		EventSub:   hub,
		EventPub:   hub,
		Context:    ctx,
		SessionSubmit: func(_ context.Context, payload map[string]any) (map[string]any, error) {
			return map[string]any{"state": "accepted"}, nil
		},
		HistoryReader: func(_ context.Context, agentID, sessionID string, limit int) ([]map[string]any, error) {
			return []map[string]any{
				{"role": "assistant", "text": "小游戏打包已完成，版本号 1.0.8"},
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
	bots       []BotInfo
	dispatched []string
}

func (d *stubBotDispatcher) ListBots(_ context.Context) ([]BotInfo, error) {
	return d.bots, nil
}

func (d *stubBotDispatcher) DispatchBot(_ context.Context, bot, prompt, _ string) (*BotDispatchResult, error) {
	d.dispatched = append(d.dispatched, bot+":"+prompt)
	return &BotDispatchResult{
		BotID:      "bot-1",
		BotName:    "视频制作 Bot",
		SessionKey: "antigravity::sess-bot-1",
		SessionID:  "sess-bot-1",
		AgentID:    "antigravity",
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

	svc := NewService(Options{
		Store:      st,
		HTTPClient: srv.Client(),
		Context:    ctx,
		SessionSubmit: func(_ context.Context, payload map[string]any) (map[string]any, error) {
			return map[string]any{"state": "accepted"}, nil
		},
		HistoryReader: func(_ context.Context, agentID, sessionID string, limit int) ([]map[string]any, error) {
			return []map[string]any{
				{"role": "assistant", "text": "直接对话回复仍可送达"},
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
