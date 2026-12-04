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
	"strconv"
	"strings"
	"time"
)

// TelegramClient implements Telegram Bot API long-polling and outbound text/photo/document delivery.
type TelegramClient struct {
	APIBaseURL string
	Token      string
	HTTPClient *http.Client
}

type telegramUser struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

type telegramChat struct {
	ID        int64  `json:"id"`
	Type      string `json:"type"` // private | group | supergroup | channel
	Title     string `json:"title"`
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

type telegramPhotoSize struct {
	FileID   string `json:"file_id"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	FileSize int    `json:"file_size"`
}

type telegramDocument struct {
	FileID   string `json:"file_id"`
	FileName string `json:"file_name"`
	MimeType string `json:"mime_type"`
	FileSize int    `json:"file_size"`
}

type telegramMessage struct {
	MessageID int64               `json:"message_id"`
	From      *telegramUser       `json:"from"`
	Chat      *telegramChat       `json:"chat"`
	Date      int64               `json:"date"`
	Text      string              `json:"text"`
	Caption   string              `json:"caption"`
	Photo     []telegramPhotoSize `json:"photo"`
	Document  *telegramDocument   `json:"document"`
}

type telegramUpdate struct {
	UpdateID int64            `json:"update_id"`
	Message  *telegramMessage `json:"message"`
}

func newTelegramClient(apiBase, token, proxyURL string, baseHTTP *http.Client) (*TelegramClient, error) {
	base := strings.TrimRight(strings.TrimSpace(apiBase), "/")
	if base == "" {
		base = DefaultTelegramAPIBase
	}
	cl := baseHTTP
	if cl == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		if trimmedProxy := strings.TrimSpace(proxyURL); trimmedProxy != "" {
			parsed, err := url.Parse(trimmedProxy)
			if err != nil {
				return nil, fmt.Errorf("%w: invalid telegram proxy_url: %v", ErrInvalid, err)
			}
			transport.Proxy = http.ProxyURL(parsed)
		}
		cl = &http.Client{
			Transport: transport,
			Timeout:   3 * time.Minute,
		}
	}
	return &TelegramClient{
		APIBaseURL: base,
		Token:      strings.TrimSpace(token),
		HTTPClient: cl,
	}, nil
}

func (c *TelegramClient) apiURL(method string) string {
	return fmt.Sprintf("%s/bot%s/%s", c.APIBaseURL, c.Token, method)
}

func (c *TelegramClient) callJSON(ctx context.Context, method string, payload any, dest any) error {
	if c.Token == "" {
		return fmt.Errorf("%w: telegram bot_token is required", ErrInvalid)
	}
	var bodyReader io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiURL(method), bodyReader)
	if err != nil {
		return err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("telegram %s: %w", method, err)
	}
	defer resp.Body.Close()
	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	var envelope struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
	}
	if err := json.Unmarshal(rawResp, &envelope); err != nil {
		return fmt.Errorf("decode telegram %s (HTTP %d): %w", method, resp.StatusCode, err)
	}
	if !envelope.OK {
		return fmt.Errorf("telegram %s error (%d): %s", method, envelope.ErrorCode, strings.TrimSpace(envelope.Description))
	}
	if dest != nil && len(envelope.Result) > 0 {
		if err := json.Unmarshal(envelope.Result, dest); err != nil {
			return fmt.Errorf("decode telegram %s result: %w", method, err)
		}
	}
	return nil
}

// GetMe validates the bot token and returns bot identity.
func (c *TelegramClient) GetMe(ctx context.Context) (*telegramUser, error) {
	var me telegramUser
	if err := c.callJSON(ctx, "getMe", nil, &me); err != nil {
		return nil, err
	}
	return &me, nil
}

// GetUpdates performs long-polling against Telegram's getUpdates endpoint.
func (c *TelegramClient) GetUpdates(ctx context.Context, offset int64, timeoutSec int) ([]telegramUpdate, error) {
	if timeoutSec <= 0 {
		timeoutSec = 25
	}
	payload := map[string]any{
		"offset":          offset,
		"timeout":         timeoutSec,
		"allowed_updates": []string{"message"},
	}
	var updates []telegramUpdate
	if err := c.callJSON(ctx, "getUpdates", payload, &updates); err != nil {
		return nil, err
	}
	return updates, nil
}

// DownloadFile downloads a Telegram attachment by file_id.
func (c *TelegramClient) DownloadFile(ctx context.Context, fileID string) ([]byte, string, error) {
	var fileInfo struct {
		FilePath string `json:"file_path"`
	}
	if err := c.callJSON(ctx, "getFile", map[string]string{"file_id": strings.TrimSpace(fileID)}, &fileInfo); err != nil {
		return nil, "", err
	}
	if strings.TrimSpace(fileInfo.FilePath) == "" {
		return nil, "", errors.New("telegram getFile returned empty file_path")
	}
	fileURL := fmt.Sprintf("%s/file/bot%s/%s", c.APIBaseURL, c.Token, strings.TrimLeft(fileInfo.FilePath, "/"))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("telegram file download HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxFileBytes)))
	if err != nil {
		return nil, "", err
	}
	ct := strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0])
	if ct == "" || ct == "application/octet-stream" {
		ct = http.DetectContentType(data)
	}
	return data, ct, nil
}

// SendText sends a text message (split into 4000-rune chunks if long).
func (c *TelegramClient) SendText(ctx context.Context, chatID, text string) error {
	cid := strings.TrimSpace(chatID)
	if cid == "" {
		return fmt.Errorf("%w: telegram chat_id is required", ErrInvalid)
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return fmt.Errorf("%w: text is required", ErrInvalid)
	}
	for _, chunk := range splitRunes(trimmed, 4000) {
		if err := c.callJSON(ctx, "sendMessage", map[string]any{
			"chat_id": cid,
			"text":    chunk,
		}, nil); err != nil {
			return err
		}
	}
	return nil
}

// SendImage sends a native Telegram photo via multipart sendPhoto.
func (c *TelegramClient) SendImage(ctx context.Context, chatID, fileName string, imgBytes []byte, caption string) error {
	return c.sendMultipartMedia(ctx, "sendPhoto", "photo", chatID, fileName, imgBytes, caption)
}

// SendVideo sends a video via sendVideo when within maxVideoInlineBytes (20 MiB);
// larger videos automatically fall back to sendDocument (file) so no compression is needed.
func (c *TelegramClient) SendVideo(ctx context.Context, chatID, fileName string, videoBytes []byte, caption string) error {
	if len(videoBytes) > maxVideoInlineBytes {
		return c.SendFile(ctx, chatID, fileName, videoBytes, caption)
	}
	err := c.sendMultipartMedia(ctx, "sendVideo", "video", chatID, fileName, videoBytes, caption)
	if err != nil && ctx.Err() == nil {
		return c.SendFile(ctx, chatID, fileName, videoBytes, caption)
	}
	return err
}

// SendFile sends a file via multipart sendDocument.
func (c *TelegramClient) SendFile(ctx context.Context, chatID, fileName string, fileBytes []byte, caption string) error {
	return c.sendMultipartMedia(ctx, "sendDocument", "document", chatID, fileName, fileBytes, caption)
}

func (c *TelegramClient) sendMultipartMedia(ctx context.Context, method, fieldName, chatID, fileName string, data []byte, caption string) error {
	if c.Token == "" {
		return fmt.Errorf("%w: telegram bot_token is required", ErrInvalid)
	}
	cid := strings.TrimSpace(chatID)
	if cid == "" {
		return fmt.Errorf("%w: telegram chat_id is required", ErrInvalid)
	}
	if len(data) == 0 {
		return fmt.Errorf("%w: media bytes are empty", ErrInvalid)
	}
	cleanName := filepath.Base(strings.TrimSpace(fileName))
	if cleanName == "" || cleanName == "." || cleanName == "/" {
		if fieldName == "photo" {
			cleanName = "qrcode.png"
		} else {
			cleanName = "attachment.bin"
		}
	}
	trimmedCap := strings.TrimSpace(caption)
	var extraCaption string
	if runes := []rune(trimmedCap); len(runes) > 1000 {
		trimmedCap = string(runes[:1000])
		extraCaption = string(runes[1000:])
	}

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	_ = writer.WriteField("chat_id", cid)
	if trimmedCap != "" {
		_ = writer.WriteField("caption", trimmedCap)
	}
	part, err := writer.CreateFormFile(fieldName, cleanName)
	if err != nil {
		return err
	}
	if _, err := part.Write(data); err != nil {
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiURL(method), &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("telegram %s: %w", method, err)
	}
	defer resp.Body.Close()
	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	var envelope struct {
		OK          bool   `json:"ok"`
		ErrorCode   int    `json:"error_code"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(rawResp, &envelope); err != nil {
		return fmt.Errorf("decode telegram %s response: %w", method, err)
	}
	if !envelope.OK {
		return fmt.Errorf("telegram %s error (%d): %s", method, envelope.ErrorCode, strings.TrimSpace(envelope.Description))
	}
	if strings.TrimSpace(extraCaption) != "" {
		return c.SendText(ctx, cid, extraCaption)
	}
	return nil
}

func (c *TelegramClient) parseInboundUpdate(ctx context.Context, upd telegramUpdate) (InboundMessage, bool) {
	msg := upd.Message
	if msg == nil || msg.Chat == nil {
		return InboundMessage{}, false
	}
	chatID := strconv.FormatInt(msg.Chat.ID, 10)
	chatType := "direct"
	if msg.Chat.Type != "private" {
		chatType = "group"
	}
	senderID := chatID
	senderName := strings.TrimSpace(msg.Chat.Title)
	if msg.From != nil {
		senderID = strconv.FormatInt(msg.From.ID, 10)
		name := strings.TrimSpace(strings.TrimSpace(msg.From.FirstName) + " " + strings.TrimSpace(msg.From.LastName))
		if name == "" && msg.From.Username != "" {
			name = "@" + msg.From.Username
		}
		if name != "" {
			senderName = name
		}
	}
	if senderName == "" && msg.Chat.Username != "" {
		senderName = "@" + msg.Chat.Username
	}

	text := strings.TrimSpace(msg.Text)
	if text == "" {
		text = strings.TrimSpace(msg.Caption)
	}
	var attachments []InboundAttachment
	if len(msg.Photo) > 0 {
		best := msg.Photo[len(msg.Photo)-1]
		if data, mediaType, err := c.DownloadFile(ctx, best.FileID); err == nil && len(data) > 0 {
			attachments = append(attachments, InboundAttachment{
				FileName:  "telegram-photo" + extForMediaType(mediaType, ".jpg"),
				MediaType: mediaType,
				Data:      data,
			})
		}
	}
	if msg.Document != nil && strings.TrimSpace(msg.Document.FileID) != "" {
		if data, mediaType, err := c.DownloadFile(ctx, msg.Document.FileID); err == nil && len(data) > 0 {
			name := strings.TrimSpace(msg.Document.FileName)
			if name == "" {
				name = "telegram-file" + extForMediaType(mediaType, ".bin")
			}
			if msg.Document.MimeType != "" {
				mediaType = msg.Document.MimeType
			}
			attachments = append(attachments, InboundAttachment{
				FileName:  name,
				MediaType: mediaType,
				Data:      data,
			})
		}
	}

	if text == "" && len(attachments) == 0 {
		return InboundMessage{}, false
	}

	return InboundMessage{
		Channel:     ChannelTelegram,
		TargetID:    chatID,
		SenderID:    senderID,
		SenderName:  senderName,
		ChatType:    chatType,
		MessageID:   strconv.FormatInt(msg.MessageID, 10),
		Text:        text,
		Attachments: attachments,
	}, true
}
