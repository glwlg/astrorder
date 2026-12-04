package imbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const dingtalkBotCallbackTopic = "/v1.0/im/bot/messages/get"

// DingTalkClient handles DingTalk Stream Mode WebSocket connections and OpenAPI outbound messages/media.
type DingTalkClient struct {
	APIBaseURL   string
	OAPIBaseURL  string
	ClientID     string
	ClientSecret string
	RobotCode    string
	HTTPClient   *http.Client

	tokenMu     sync.Mutex
	accessToken string
	tokenExpiry time.Time
}

type dingtalkStreamOpenResp struct {
	Endpoint string `json:"endpoint"`
	Ticket   string `json:"ticket"`
	Code     string `json:"code"`
	Message  string `json:"message"`
}

type dingtalkStreamFrame struct {
	SpecVersion string            `json:"specVersion"`
	Type        string            `json:"type"` // SYSTEM | CALLBACK | EVENT
	Headers     map[string]string `json:"headers"`
	Data        string            `json:"data"`
}

type dingtalkStreamAck struct {
	Code    int               `json:"code"`
	Headers map[string]string `json:"headers"`
	Message string            `json:"message"`
	Data    string            `json:"data"`
}

type dingtalkBotMessage struct {
	MsgID            string `json:"msgId"`
	ConversationID   string `json:"conversationId"`
	ConversationType string `json:"conversationType"` // "1" private, "2" group
	SenderStaffID    string `json:"senderStaffId"`
	SenderID         string `json:"senderId"`
	SenderNick       string `json:"senderNick"`
	RobotCode        string `json:"robotCode"`
	MsgType          string `json:"msgtype"`
	Text             struct {
		Content string `json:"content"`
	} `json:"text"`
	Content map[string]any `json:"content"`
}

func newDingTalkClient(apiBase, oapiBase, clientID, clientSecret, robotCode string, httpClient *http.Client) *DingTalkClient {
	api := strings.TrimRight(strings.TrimSpace(apiBase), "/")
	if api == "" {
		api = DefaultDingTalkAPIBase
	}
	oapi := strings.TrimRight(strings.TrimSpace(oapiBase), "/")
	if oapi == "" {
		oapi = DefaultDingTalkOAPIBase
	}
	rc := strings.TrimSpace(robotCode)
	if rc == "" {
		rc = strings.TrimSpace(clientID)
	}
	cl := httpClient
	if cl == nil {
		cl = &http.Client{Timeout: 2 * time.Minute}
	}
	return &DingTalkClient{
		APIBaseURL:   api,
		OAPIBaseURL:  oapi,
		ClientID:     strings.TrimSpace(clientID),
		ClientSecret: strings.TrimSpace(clientSecret),
		RobotCode:    rc,
		HTTPClient:   cl,
	}
}

// GetAccessToken fetches (and caches) a DingTalk enterprise app OAuth2 access token.
func (c *DingTalkClient) GetAccessToken(ctx context.Context) (string, error) {
	c.tokenMu.Lock()
	if c.accessToken != "" && time.Now().Add(5*time.Minute).Before(c.tokenExpiry) {
		tok := c.accessToken
		c.tokenMu.Unlock()
		return tok, nil
	}
	c.tokenMu.Unlock()

	if c.ClientID == "" || c.ClientSecret == "" {
		return "", fmt.Errorf("%w: dingtalk client_id and client_secret are required", ErrInvalid)
	}
	body, _ := json.Marshal(map[string]string{
		"appKey":    c.ClientID,
		"appSecret": c.ClientSecret,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.APIBaseURL+"/v1.0/oauth2/accessToken", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("dingtalk accessToken request: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("dingtalk accessToken HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		AccessToken string `json:"accessToken"`
		ExpireIn    int64  `json:"expireIn"`
		Message     string `json:"message"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("decode dingtalk accessToken: %w", err)
	}
	if out.AccessToken == "" {
		return "", fmt.Errorf("dingtalk accessToken empty: %s", strings.TrimSpace(out.Message))
	}
	ttl := time.Duration(out.ExpireIn) * time.Second
	if ttl <= 0 {
		ttl = 2 * time.Hour
	}
	c.tokenMu.Lock()
	c.accessToken = out.AccessToken
	c.tokenExpiry = time.Now().Add(ttl)
	c.tokenMu.Unlock()
	return out.AccessToken, nil
}

// OpenStreamConnection requests a DingTalk Stream Mode WebSocket endpoint + one-time ticket.
func (c *DingTalkClient) OpenStreamConnection(ctx context.Context) (*dingtalkStreamOpenResp, error) {
	if c.ClientID == "" || c.ClientSecret == "" {
		return nil, fmt.Errorf("%w: dingtalk client_id and client_secret are required", ErrInvalid)
	}
	payload := map[string]any{
		"clientId":     c.ClientID,
		"clientSecret": c.ClientSecret,
		"subscriptions": []map[string]string{
			{
				"type":  "CALLBACK",
				"topic": dingtalkBotCallbackTopic,
			},
		},
		"ua": "astrorder-im-bridge/1.0.0",
	}
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.APIBaseURL+"/v1.0/gateway/connections/open", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("dingtalk stream open: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("dingtalk stream open HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out dingtalkStreamOpenResp
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decode dingtalk stream open: %w", err)
	}
	if out.Endpoint == "" || out.Ticket == "" {
		return nil, fmt.Errorf("dingtalk stream open missing endpoint/ticket: %s %s", out.Code, out.Message)
	}
	return &out, nil
}

// RunStreamSession connects one DingTalk Stream Mode WebSocket session until disconnect or ctx cancel.
func (c *DingTalkClient) RunStreamSession(ctx context.Context, onConnected func(), onMessage func(InboundMessage)) error {
	openInfo, err := c.OpenStreamConnection(ctx)
	if err != nil {
		return err
	}
	sep := "?"
	if strings.Contains(openInfo.Endpoint, "?") {
		sep = "&"
	}
	wsURL := openInfo.Endpoint + sep + "ticket=" + url.QueryEscape(openInfo.Ticket)
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPClient: c.HTTPClient,
	})
	if err != nil {
		return fmt.Errorf("dingtalk stream dial: %w", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "shutdown")
	conn.SetReadLimit(4 << 20)
	if onConnected != nil {
		onConnected()
	}

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		var frame dingtalkStreamFrame
		if err := json.Unmarshal(data, &frame); err != nil {
			continue
		}
		msgID := frame.Headers["messageId"]
		topic := frame.Headers["topic"]
		switch strings.ToUpper(frame.Type) {
		case "SYSTEM":
			if strings.EqualFold(topic, "ping") {
				ack := dingtalkStreamAck{
					Code:    200,
					Headers: map[string]string{"contentType": "application/json", "messageId": msgID},
					Message: "OK",
					Data:    frame.Data,
				}
				ackBytes, _ := json.Marshal(ack)
				_ = conn.Write(ctx, websocket.MessageText, ackBytes)
			} else if strings.EqualFold(topic, "disconnect") {
				return errors.New("dingtalk gateway requested disconnect")
			}
		case "CALLBACK":
			// Always ACK quickly so DingTalk does not retry the callback.
			ack := dingtalkStreamAck{
				Code:    200,
				Headers: map[string]string{"contentType": "application/json", "messageId": msgID},
				Message: "OK",
				Data:    `{"response":{"status":"ok"}}`,
			}
			ackBytes, _ := json.Marshal(ack)
			_ = conn.Write(ctx, websocket.MessageText, ackBytes)

			if topic == dingtalkBotCallbackTopic && onMessage != nil {
				rawPayload := frame.Data
				go func() {
					if msg, ok := c.parseBotCallback(ctx, rawPayload); ok {
						onMessage(msg)
					}
				}()
			}
		}
	}
}

func (c *DingTalkClient) parseBotCallback(ctx context.Context, rawData string) (InboundMessage, bool) {
	var ev dingtalkBotMessage
	if err := json.Unmarshal([]byte(rawData), &ev); err != nil {
		return InboundMessage{}, false
	}
	sender := strings.TrimSpace(ev.SenderStaffID)
	if sender == "" {
		sender = strings.TrimSpace(ev.SenderID)
	}
	chatType := "direct"
	targetID := "user:" + sender
	if ev.ConversationType == "2" && strings.TrimSpace(ev.ConversationID) != "" {
		chatType = "group"
		targetID = "group:" + strings.TrimSpace(ev.ConversationID)
	}
	if sender == "" && chatType == "direct" {
		return InboundMessage{}, false
	}

	var textParts []string
	var attachments []InboundAttachment
	robotCode := strings.TrimSpace(ev.RobotCode)
	if robotCode == "" {
		robotCode = c.RobotCode
	}

	switch strings.ToLower(strings.TrimSpace(ev.MsgType)) {
	case "text", "":
		if t := strings.TrimSpace(ev.Text.Content); t != "" {
			textParts = append(textParts, t)
		}
	case "picture":
		if code, _ := ev.Content["downloadCode"].(string); code != "" {
			if data, mediaType, err := c.DownloadRobotFile(ctx, robotCode, code); err == nil && len(data) > 0 {
				attachments = append(attachments, InboundAttachment{
					FileName:  "dingtalk-image" + extForMediaType(mediaType, ".png"),
					MediaType: mediaType,
					Data:      data,
				})
			}
		}
	case "file":
		if code, _ := ev.Content["downloadCode"].(string); code != "" {
			fileName, _ := ev.Content["fileName"].(string)
			if strings.TrimSpace(fileName) == "" {
				fileName = "dingtalk-file.bin"
			}
			if data, mediaType, err := c.DownloadRobotFile(ctx, robotCode, code); err == nil && len(data) > 0 {
				attachments = append(attachments, InboundAttachment{
					FileName:  fileName,
					MediaType: mediaType,
					Data:      data,
				})
			}
		}
	case "richtext":
		if list, ok := ev.Content["richText"].([]any); ok {
			for _, item := range list {
				m, _ := item.(map[string]any)
				if m == nil {
					continue
				}
				if t, ok := m["text"].(string); ok && strings.TrimSpace(t) != "" {
					textParts = append(textParts, strings.TrimSpace(t))
				}
				if code, ok := m["downloadCode"].(string); ok && strings.TrimSpace(code) != "" {
					if data, mediaType, err := c.DownloadRobotFile(ctx, robotCode, code); err == nil && len(data) > 0 {
						attachments = append(attachments, InboundAttachment{
							FileName:  "dingtalk-rich" + extForMediaType(mediaType, ".png"),
							MediaType: mediaType,
							Data:      data,
						})
					}
				}
			}
		}
	default:
		if t := strings.TrimSpace(ev.Text.Content); t != "" {
			textParts = append(textParts, t)
		}
	}

	if len(textParts) == 0 && len(attachments) == 0 {
		return InboundMessage{}, false
	}

	return InboundMessage{
		Channel:     ChannelDingTalk,
		TargetID:    targetID,
		SenderID:    sender,
		SenderName:  strings.TrimSpace(ev.SenderNick),
		ChatType:    chatType,
		MessageID:   strings.TrimSpace(ev.MsgID),
		Text:        strings.Join(textParts, "\n"),
		Attachments: attachments,
	}, true
}

// DownloadRobotFile exchanges a DingTalk downloadCode for raw file bytes.
func (c *DingTalkClient) DownloadRobotFile(ctx context.Context, robotCode, downloadCode string) ([]byte, string, error) {
	token, err := c.GetAccessToken(ctx)
	if err != nil {
		return nil, "", err
	}
	payload, _ := json.Marshal(map[string]string{
		"downloadCode": strings.TrimSpace(downloadCode),
		"robotCode":    strings.TrimSpace(robotCode),
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.APIBaseURL+"/v1.0/robot/messageFiles/download", bytes.NewReader(payload))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-acs-dingtalk-access-token", token)
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("dingtalk downloadUrl HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		DownloadURL string `json:"downloadUrl"`
	}
	if err := json.Unmarshal(body, &out); err != nil || strings.TrimSpace(out.DownloadURL) == "" {
		return nil, "", errors.New("dingtalk downloadUrl response missing downloadUrl")
	}
	fileReq, err := http.NewRequestWithContext(ctx, http.MethodGet, out.DownloadURL, nil)
	if err != nil {
		return nil, "", err
	}
	fileResp, err := c.HTTPClient.Do(fileReq)
	if err != nil {
		return nil, "", err
	}
	defer fileResp.Body.Close()
	if fileResp.StatusCode < 200 || fileResp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("dingtalk file fetch HTTP %d", fileResp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(fileResp.Body, int64(maxFileBytes)))
	if err != nil {
		return nil, "", err
	}
	ct := strings.TrimSpace(strings.Split(fileResp.Header.Get("Content-Type"), ";")[0])
	if ct == "" {
		ct = http.DetectContentType(data)
	}
	return data, ct, nil
}

// UploadMedia uploads image or file bytes to DingTalk OAPI temporary media storage and returns media_id.
func (c *DingTalkClient) UploadMedia(ctx context.Context, mediaType, fileName string, data []byte) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("%w: media bytes are empty", ErrInvalid)
	}
	token, err := c.GetAccessToken(ctx)
	if err != nil {
		return "", err
	}
	cleanName := filepath.Base(strings.TrimSpace(fileName))
	if cleanName == "" || cleanName == "." || cleanName == "/" {
		if mediaType == "image" {
			cleanName = "image.png"
		} else {
			cleanName = "attachment.bin"
		}
	}
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile("media", cleanName)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(data); err != nil {
		return "", err
	}
	if err := writer.Close(); err != nil {
		return "", err
	}
	uploadURL := fmt.Sprintf("%s/media/upload?access_token=%s&type=%s",
		c.OAPIBaseURL,
		url.QueryEscape(token),
		url.QueryEscape(mediaType),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, uploadURL, &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("dingtalk media upload: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("dingtalk media upload HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
		MediaID string `json:"media_id"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("decode dingtalk media upload: %w", err)
	}
	if out.ErrCode != 0 || strings.TrimSpace(out.MediaID) == "" {
		return "", fmt.Errorf("dingtalk media upload failed (%d): %s", out.ErrCode, strings.TrimSpace(out.ErrMsg))
	}
	return out.MediaID, nil
}

func (c *DingTalkClient) sendRobotMessage(ctx context.Context, target, msgKey string, msgParam any) error {
	token, err := c.GetAccessToken(ctx)
	if err != nil {
		return err
	}
	paramJSON, err := json.Marshal(msgParam)
	if err != nil {
		return err
	}
	t := strings.TrimSpace(target)
	if t == "" {
		return fmt.Errorf("%w: dingtalk target is required (user:<staffId> or group:<openConversationId>)", ErrInvalid)
	}

	var endpoint string
	var body map[string]any
	if strings.HasPrefix(t, "group:") {
		cid := strings.TrimSpace(strings.TrimPrefix(t, "group:"))
		if cid == "" {
			return fmt.Errorf("%w: dingtalk group openConversationId is empty", ErrInvalid)
		}
		endpoint = c.APIBaseURL + "/v1.0/robot/groupMessages/send"
		body = map[string]any{
			"openConversationId": cid,
			"robotCode":          c.RobotCode,
			"msgKey":             msgKey,
			"msgParam":           string(paramJSON),
		}
	} else {
		uid := strings.TrimSpace(strings.TrimPrefix(t, "user:"))
		if uid == "" {
			return fmt.Errorf("%w: dingtalk userId is empty", ErrInvalid)
		}
		endpoint = c.APIBaseURL + "/v1.0/robot/oToMessages/batchSend"
		body = map[string]any{
			"robotCode": c.RobotCode,
			"userIds":   []string{uid},
			"msgKey":    msgKey,
			"msgParam":  string(paramJSON),
		}
	}

	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-acs-dingtalk-access-token", token)
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("dingtalk send message: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("dingtalk send HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	return nil
}

// SendText sends a markdown/text message to a DingTalk user or group.
func (c *DingTalkClient) SendText(ctx context.Context, target, text string) error {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return fmt.Errorf("%w: text is required", ErrInvalid)
	}
	chunks := splitRunes(trimmed, 4000)
	for _, chunk := range chunks {
		title := firstLineSnippet(chunk, 40)
		if title == "" {
			title = "星序消息"
		}
		if err := c.sendRobotMessage(ctx, target, "sampleMarkdown", map[string]string{
			"title": title,
			"text":  chunk,
		}); err != nil {
			return err
		}
	}
	return nil
}

// SendImage uploads imgBytes via /media/upload and sends a native DingTalk sampleImageMsg.
func (c *DingTalkClient) SendImage(ctx context.Context, target, fileName string, imgBytes []byte, caption string) error {
	if strings.TrimSpace(caption) != "" {
		if err := c.SendText(ctx, target, caption); err != nil {
			return err
		}
	}
	mediaID, err := c.UploadMedia(ctx, "image", fileName, imgBytes)
	if err != nil {
		return err
	}
	return c.sendRobotMessage(ctx, target, "sampleImageMsg", map[string]string{
		"photoURL": mediaID,
	})
}

// SendVideo delivers a video file via DingTalk sampleFile (avoids thumbnail metadata requirements).
func (c *DingTalkClient) SendVideo(ctx context.Context, target, fileName string, videoBytes []byte, caption string) error {
	return c.SendFile(ctx, target, fileName, videoBytes, caption)
}

// SendFile uploads fileBytes via /media/upload and sends a DingTalk sampleFile message.
func (c *DingTalkClient) SendFile(ctx context.Context, target, fileName string, fileBytes []byte, caption string) error {
	if strings.TrimSpace(caption) != "" {
		if err := c.SendText(ctx, target, caption); err != nil {
			return err
		}
	}
	cleanName := filepath.Base(strings.TrimSpace(fileName))
	if cleanName == "" || cleanName == "." || cleanName == "/" {
		cleanName = "attachment.bin"
	}
	mediaID, err := c.UploadMedia(ctx, "file", cleanName, fileBytes)
	if err != nil {
		return err
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(cleanName)), ".")
	if ext == "" {
		ext = "bin"
	}
	return c.sendRobotMessage(ctx, target, "sampleFile", map[string]string{
		"mediaId":  mediaID,
		"fileName": cleanName,
		"fileType": ext,
	})
}

func firstLineSnippet(s string, maxRunes int) string {
	line := strings.TrimSpace(strings.SplitN(strings.ReplaceAll(s, "\r\n", "\n"), "\n", 2)[0])
	runes := []rune(line)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes])
	}
	return line
}

func extForMediaType(mediaType, fallback string) string {
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	default:
		return fallback
	}
}
