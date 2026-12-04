package imbridge

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	wechatChannelVersion     = "2.0.0"
	wechatBotType            = "3"
	wechatErrSessionExpired  = -14
	wechatMediaTypeImage     = 1
	wechatMediaTypeVideo     = 2
	wechatMediaTypeFile      = 3
	wechatMessageTypeUser    = 1
	wechatMessageTypeBot     = 2
	wechatMessageStateFinish = 2
	wechatItemTypeText       = 1
	wechatItemTypeImage      = 2
	wechatItemTypeVoice      = 3
	wechatItemTypeFile       = 4
	wechatItemTypeVideo      = 5
)

// WeChatClient speaks the official Tencent WeChat iLink Bot HTTP/JSON + CDN protocol.
type WeChatClient struct {
	BaseURL    string
	CDNBaseURL string
	Token      string
	HTTPClient *http.Client
}

// WeChatQRResponse is returned by GET /ilink/bot/get_bot_qrcode.
type WeChatQRResponse struct {
	QRCode           string `json:"qrcode"`
	QRCodeImgContent string `json:"qrcode_img_content"`
	Ret              int    `json:"ret"`
	ErrCode          int    `json:"errcode"`
	ErrMsg           string `json:"errmsg"`
}

// WeChatQRStatusResponse is returned by GET /ilink/bot/get_qrcode_status.
type WeChatQRStatusResponse struct {
	Status      string `json:"status"` // wait | scaned | confirmed | expired
	BotToken    string `json:"bot_token"`
	ILinkBotID  string `json:"ilink_bot_id"`
	BaseURL     string `json:"baseurl"`
	ILinkUserID string `json:"ilink_user_id"`
	Ret         int    `json:"ret"`
	ErrCode     int    `json:"errcode"`
	ErrMsg      string `json:"errmsg"`
}

// WeChatUpdatesResponse is returned by POST /ilink/bot/getupdates.
type WeChatUpdatesResponse struct {
	Ret                 int                `json:"ret"`
	ErrCode             int                `json:"errcode"`
	ErrMsg              string             `json:"errmsg"`
	Msgs                []WeChatRawMessage `json:"msgs"`
	GetUpdatesBuf       string             `json:"get_updates_buf"`
	LongPollingTimeoutM int                `json:"longpolling_timeout_ms"`
}

type WeChatRawMessage struct {
	Seq          int64               `json:"seq"`
	MessageID    int64               `json:"message_id"`
	FromUserID   string              `json:"from_user_id"`
	ToUserID     string              `json:"to_user_id"`
	ClientID     string              `json:"client_id"`
	CreateTimeMs int64               `json:"create_time_ms"`
	MessageType  int                 `json:"message_type"`
	MessageState int                 `json:"message_state"`
	ContextToken string              `json:"context_token"`
	ItemList     []WeChatMessageItem `json:"item_list"`
}

type WeChatMessageItem struct {
	Type      int              `json:"type"`
	TextItem  *WeChatTextItem  `json:"text_item,omitempty"`
	ImageItem *WeChatImageItem `json:"image_item,omitempty"`
	VoiceItem *WeChatVoiceItem `json:"voice_item,omitempty"`
	FileItem  *WeChatFileItem  `json:"file_item,omitempty"`
	VideoItem *WeChatVideoItem `json:"video_item,omitempty"`
}

type WeChatTextItem struct {
	Text string `json:"text"`
}

type WeChatVoiceItem struct {
	Text     string `json:"text,omitempty"`
	Playtime int    `json:"playtime,omitempty"`
}

type WeChatCDNMedia struct {
	EncryptQueryParam string `json:"encrypt_query_param,omitempty"`
	AESKey            string `json:"aes_key,omitempty"`
	EncryptType       int    `json:"encrypt_type,omitempty"`
}

type WeChatImageItem struct {
	Media   *WeChatCDNMedia `json:"media,omitempty"`
	AESKey  string          `json:"aeskey,omitempty"` // optional top-level hex key on inbound images
	MidSize int             `json:"mid_size,omitempty"`
}

type WeChatFileItem struct {
	Media    *WeChatCDNMedia `json:"media,omitempty"`
	FileName string          `json:"file_name,omitempty"`
	MD5      string          `json:"md5,omitempty"`
	Len      string          `json:"len,omitempty"`
}

type WeChatVideoItem struct {
	Media     *WeChatCDNMedia `json:"media,omitempty"`
	VideoSize int             `json:"video_size,omitempty"`
}

type wechatGetUploadURLResponse struct {
	Ret           int    `json:"ret"`
	ErrCode       int    `json:"errcode"`
	ErrMsg        string `json:"errmsg"`
	UploadParam   string `json:"upload_param"`
	UploadFullURL string `json:"upload_full_url"`
}

type wechatUploadedMedia struct {
	DownloadQueryParam string
	AESKeyHex          string
	RawMD5             string
	RawSize            int
	CipherSize         int
}

func newWeChatClient(baseURL, cdnBaseURL, token string, httpClient *http.Client) *WeChatClient {
	b := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if b == "" {
		b = DefaultWeChatBaseURL
	}
	c := strings.TrimRight(strings.TrimSpace(cdnBaseURL), "/")
	if c == "" {
		c = DefaultWeChatCDNBaseURL
	}
	cl := httpClient
	if cl == nil {
		cl = &http.Client{Timeout: 3 * time.Minute}
	}
	return &WeChatClient{
		BaseURL:    b,
		CDNBaseURL: c,
		Token:      strings.TrimSpace(token),
		HTTPClient: cl,
	}
}

func randomWeChatUIN() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	v := binary.BigEndian.Uint32(b[:])
	return base64.StdEncoding.EncodeToString([]byte(strconv.FormatUint(uint64(v), 10)))
}

func randomHexBytes(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (c *WeChatClient) applyAuthHeaders(req *http.Request) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("AuthorizationType", "ilink_bot_token")
	req.Header.Set("X-WECHAT-UIN", randomWeChatUIN())
	req.Header.Set("iLink-App-ClientVersion", "1")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
}

// GetBotQRCode requests a fresh WeChat iLink Bot login QR code.
func (c *WeChatClient) GetBotQRCode(ctx context.Context) (*WeChatQRResponse, error) {
	endpoint := c.BaseURL + "/ilink/bot/get_bot_qrcode?bot_type=" + wechatBotType
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("iLink-App-ClientVersion", "1")
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request wechat qr code: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("read wechat qr response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("wechat get_bot_qrcode HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out WeChatQRResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decode wechat qr response: %w", err)
	}
	if out.QRCode == "" || out.QRCodeImgContent == "" {
		msg := strings.TrimSpace(out.ErrMsg)
		if msg == "" {
			msg = "empty qrcode payload from iLink server"
		}
		return nil, fmt.Errorf("wechat get_bot_qrcode failed (ret=%d errcode=%d): %s", out.Ret, out.ErrCode, msg)
	}
	return &out, nil
}

// GetQRCodeStatus polls the scan/confirmation state of an active WeChat iLink QR code.
func (c *WeChatClient) GetQRCodeStatus(ctx context.Context, qrcode string) (*WeChatQRStatusResponse, error) {
	endpoint := c.BaseURL + "/ilink/bot/get_qrcode_status?qrcode=" + url.QueryEscape(strings.TrimSpace(qrcode))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("iLink-App-ClientVersion", "1")
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("poll wechat qr status: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("read wechat qr status: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("wechat get_qrcode_status HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out WeChatQRStatusResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decode wechat qr status: %w", err)
	}
	return &out, nil
}

func (c *WeChatClient) postJSON(ctx context.Context, apiPath string, payload any, out any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+apiPath, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	c.applyAuthHeaders(req)
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("wechat %s HTTP %d: %s", apiPath, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if out != nil && len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, out); err != nil {
			return fmt.Errorf("decode wechat %s response: %w", apiPath, err)
		}
	}
	return nil
}

// GetUpdates performs one iLink Bot long-poll request for inbound messages.
func (c *WeChatClient) GetUpdates(ctx context.Context, cursor string) (*WeChatUpdatesResponse, error) {
	payload := map[string]any{
		"get_updates_buf": cursor,
		"base_info": map[string]any{
			"channel_version": wechatChannelVersion,
		},
	}
	var out WeChatUpdatesResponse
	if err := c.postJSON(ctx, "/ilink/bot/getupdates", payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SendText sends a text message (automatically split if exceeding 2000 runes).
func (c *WeChatClient) SendText(ctx context.Context, toUserID, contextToken, text string) error {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return fmt.Errorf("%w: text is required", ErrInvalid)
	}
	chunks := splitRunes(trimmed, 2000)
	for _, chunk := range chunks {
		if err := c.sendItems(ctx, toUserID, contextToken, []WeChatMessageItem{
			{
				Type:     wechatItemTypeText,
				TextItem: &WeChatTextItem{Text: chunk},
			},
		}); err != nil {
			return err
		}
	}
	return nil
}

// SendImage encrypts and uploads imgBytes to WeChat CDN and dispatches a native image_item message.
// When caption is non-empty, it is sent as a separate text_item message first (iLink forbids mixing item types).
func (c *WeChatClient) SendImage(ctx context.Context, toUserID, contextToken string, imgBytes []byte, caption string) error {
	if len(imgBytes) == 0 {
		return fmt.Errorf("%w: image data is empty", ErrInvalid)
	}
	if strings.TrimSpace(caption) != "" {
		if err := c.SendText(ctx, toUserID, contextToken, caption); err != nil {
			return err
		}
	}
	uploaded, err := c.uploadMedia(ctx, toUserID, wechatMediaTypeImage, imgBytes)
	if err != nil {
		return err
	}
	// Official openclaw-weixin convention: image_item.media.aes_key is base64(asciiHexKey).
	aesKeyB64 := base64.StdEncoding.EncodeToString([]byte(uploaded.AESKeyHex))
	return c.sendItems(ctx, toUserID, contextToken, []WeChatMessageItem{
		{
			Type: wechatItemTypeImage,
			ImageItem: &WeChatImageItem{
				Media: &WeChatCDNMedia{
					EncryptQueryParam: uploaded.DownloadQueryParam,
					AESKey:            aesKeyB64,
					EncryptType:       1,
				},
				MidSize: uploaded.CipherSize,
			},
		},
	})
}

// SendVideo uploads and sends a native WeChat video_item when the video is a compact MP4
// within maxVideoInlineBytes (20 MiB); larger videos or non-MP4 formats automatically fall
// back to SendFile (file_item, up to 100 MiB) without requiring transcoding.
func (c *WeChatClient) SendVideo(ctx context.Context, toUserID, contextToken, fileName string, videoBytes []byte, caption string) error {
	if len(videoBytes) == 0 {
		return fmt.Errorf("%w: video data is empty", ErrInvalid)
	}
	if len(videoBytes) > maxVideoInlineBytes || !isWeChatInlineVideoFile(fileName) {
		return c.SendFile(ctx, toUserID, contextToken, fileName, videoBytes, caption)
	}
	uploaded, err := c.uploadMedia(ctx, toUserID, wechatMediaTypeVideo, videoBytes)
	if err != nil {
		if ctx.Err() != nil {
			return err
		}
		return c.SendFile(ctx, toUserID, contextToken, fileName, videoBytes, caption)
	}
	if strings.TrimSpace(caption) != "" {
		if err := c.SendText(ctx, toUserID, contextToken, caption); err != nil {
			return err
		}
	}
	aesKeyB64 := base64.StdEncoding.EncodeToString([]byte(uploaded.AESKeyHex))
	err = c.sendItems(ctx, toUserID, contextToken, []WeChatMessageItem{
		{
			Type: wechatItemTypeVideo,
			VideoItem: &WeChatVideoItem{
				Media: &WeChatCDNMedia{
					EncryptQueryParam: uploaded.DownloadQueryParam,
					AESKey:            aesKeyB64,
					EncryptType:       1,
				},
				VideoSize: uploaded.CipherSize,
			},
		},
	})
	if err != nil && !errors.Is(err, ErrNeedsContext) && ctx.Err() == nil {
		// Caption was already delivered above; fall back to file_item without duplicating caption.
		return c.SendFile(ctx, toUserID, contextToken, fileName, videoBytes, "")
	}
	return err
}

func isWeChatInlineVideoFile(fileName string) bool {
	return strings.EqualFold(filepath.Ext(strings.TrimSpace(fileName)), ".mp4")
}

// SendFile encrypts and uploads a generic file to WeChat CDN and dispatches a native file_item message.
func (c *WeChatClient) SendFile(ctx context.Context, toUserID, contextToken, fileName string, fileBytes []byte, caption string) error {
	if len(fileBytes) == 0 {
		return fmt.Errorf("%w: file data is empty", ErrInvalid)
	}
	cleanName := filepath.Base(strings.TrimSpace(fileName))
	if cleanName == "" || cleanName == "." || cleanName == "/" {
		cleanName = "attachment.bin"
	}
	uploaded, err := c.uploadMedia(ctx, toUserID, wechatMediaTypeFile, fileBytes)
	if err != nil {
		return err
	}
	if strings.TrimSpace(caption) != "" {
		if err := c.SendText(ctx, toUserID, contextToken, caption); err != nil {
			return err
		}
	}
	aesKeyB64 := base64.StdEncoding.EncodeToString([]byte(uploaded.AESKeyHex))
	return c.sendItems(ctx, toUserID, contextToken, []WeChatMessageItem{
		{
			Type: wechatItemTypeFile,
			FileItem: &WeChatFileItem{
				Media: &WeChatCDNMedia{
					EncryptQueryParam: uploaded.DownloadQueryParam,
					AESKey:            aesKeyB64,
					EncryptType:       1,
				},
				FileName: cleanName,
				MD5:      uploaded.RawMD5,
				Len:      strconv.Itoa(uploaded.RawSize),
			},
		},
	})
}

func (c *WeChatClient) sendItems(ctx context.Context, toUserID, contextToken string, items []WeChatMessageItem) error {
	toUserID = strings.TrimSpace(toUserID)
	contextToken = strings.TrimSpace(contextToken)
	if toUserID == "" {
		return fmt.Errorf("%w: wechat to_user_id is required", ErrInvalid)
	}
	if contextToken == "" {
		return fmt.Errorf("%w: 请先在微信中给机器人发一条任意消息以激活会话上下文", ErrNeedsContext)
	}
	payload := map[string]any{
		"msg": map[string]any{
			"from_user_id":  "",
			"to_user_id":    toUserID,
			"client_id":     "astrorder-" + randomHexBytes(8),
			"message_type":  wechatMessageTypeBot,
			"message_state": wechatMessageStateFinish,
			"context_token": contextToken,
			"item_list":     items,
		},
		"base_info": map[string]any{
			"channel_version": wechatChannelVersion,
		},
	}
	var resp struct {
		Ret      int    `json:"ret"`
		ErrCode  int    `json:"errcode"`
		ErrMsg   string `json:"errmsg"`
		BaseResp *struct {
			Ret     int    `json:"ret"`
			ErrCode int    `json:"errcode"`
			ErrMsg  string `json:"errmsg"`
		} `json:"base_resp"`
	}
	if err := c.postJSON(ctx, "/ilink/bot/sendmessage", payload, &resp); err != nil {
		return err
	}
	retCode := resp.Ret
	errCode := resp.ErrCode
	errMsg := strings.TrimSpace(resp.ErrMsg)
	if resp.BaseResp != nil {
		if retCode == 0 && resp.BaseResp.Ret != 0 {
			retCode = resp.BaseResp.Ret
		}
		if errCode == 0 && resp.BaseResp.ErrCode != 0 {
			errCode = resp.BaseResp.ErrCode
		}
		if errMsg == "" && strings.TrimSpace(resp.BaseResp.ErrMsg) != "" {
			errMsg = strings.TrimSpace(resp.BaseResp.ErrMsg)
		}
	}
	if retCode != 0 || errCode != 0 {
		msg := errMsg
		if msg == "" {
			msg = fmt.Sprintf("ret=%d errcode=%d", retCode, errCode)
		}
		if retCode == wechatErrSessionExpired || errCode == wechatErrSessionExpired ||
			strings.Contains(strings.ToLower(msg), "context") || strings.Contains(strings.ToLower(msg), "session") {
			return fmt.Errorf("%w: %s", ErrNeedsContext, msg)
		}
		return fmt.Errorf("wechat sendmessage failed: %s", msg)
	}
	return nil
}

func wechatMediaLimit(mediaType int) int {
	switch mediaType {
	case wechatMediaTypeImage:
		return maxImageBytes
	case wechatMediaTypeVideo:
		return maxVideoInlineBytes
	default:
		return maxFileBytes
	}
}

func (c *WeChatClient) uploadMedia(ctx context.Context, toUserID string, mediaType int, plain []byte) (*wechatUploadedMedia, error) {
	if len(plain) == 0 {
		return nil, fmt.Errorf("%w: media bytes are empty", ErrInvalid)
	}
	limit := wechatMediaLimit(mediaType)
	if len(plain) > limit {
		return nil, fmt.Errorf("%w: media exceeds %d MiB limit", ErrInvalid, limit>>20)
	}
	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		return nil, err
	}
	aesKeyHex := hex.EncodeToString(keyBytes)
	fileKey := randomHexBytes(16)
	rawSum := md5.Sum(plain)
	rawMD5 := hex.EncodeToString(rawSum[:])

	ciphertext, err := encryptAES128ECB(plain, keyBytes)
	if err != nil {
		return nil, fmt.Errorf("encrypt media for wechat cdn: %w", err)
	}

	reqBody := map[string]any{
		"filekey":       fileKey,
		"media_type":    mediaType,
		"to_user_id":    strings.TrimSpace(toUserID),
		"rawsize":       len(plain),
		"rawfilemd5":    rawMD5,
		"filesize":      len(ciphertext),
		"no_need_thumb": true,
		"aeskey":        aesKeyHex,
		"base_info": map[string]any{
			"channel_version": wechatChannelVersion,
		},
	}
	var upResp wechatGetUploadURLResponse
	if err := c.postJSON(ctx, "/ilink/bot/getuploadurl", reqBody, &upResp); err != nil {
		return nil, fmt.Errorf("wechat getuploadurl: %w", err)
	}
	if upResp.Ret != 0 || upResp.ErrCode != 0 {
		return nil, fmt.Errorf("wechat getuploadurl failed (ret=%d errcode=%d): %s", upResp.Ret, upResp.ErrCode, strings.TrimSpace(upResp.ErrMsg))
	}

	uploadURL := strings.TrimSpace(upResp.UploadFullURL)
	if uploadURL == "" {
		if strings.TrimSpace(upResp.UploadParam) == "" {
			return nil, errors.New("wechat getuploadurl returned neither upload_full_url nor upload_param")
		}
		uploadURL = fmt.Sprintf("%s/upload?encrypted_query_param=%s&filekey=%s",
			c.CDNBaseURL,
			url.QueryEscape(upResp.UploadParam),
			url.QueryEscape(fileKey),
		)
	}

	cdnReq, err := http.NewRequestWithContext(ctx, http.MethodPost, uploadURL, bytes.NewReader(ciphertext))
	if err != nil {
		return nil, err
	}
	cdnReq.Header.Set("Content-Type", "application/octet-stream")
	cdnResp, err := c.HTTPClient.Do(cdnReq)
	if err != nil {
		return nil, fmt.Errorf("upload encrypted media to wechat cdn: %w", err)
	}
	defer cdnResp.Body.Close()
	cdnBody, _ := io.ReadAll(io.LimitReader(cdnResp.Body, 64<<10))
	if cdnResp.StatusCode < 200 || cdnResp.StatusCode >= 300 {
		errHdr := strings.TrimSpace(cdnResp.Header.Get("x-error-message"))
		if errHdr == "" {
			errHdr = strings.TrimSpace(string(cdnBody))
		}
		return nil, fmt.Errorf("wechat cdn upload HTTP %d: %s", cdnResp.StatusCode, errHdr)
	}
	downloadParam := strings.TrimSpace(cdnResp.Header.Get("x-encrypted-param"))
	if downloadParam == "" {
		return nil, errors.New("wechat cdn upload succeeded but missing x-encrypted-param header")
	}
	return &wechatUploadedMedia{
		DownloadQueryParam: downloadParam,
		AESKeyHex:          aesKeyHex,
		RawMD5:             rawMD5,
		RawSize:            len(plain),
		CipherSize:         len(ciphertext),
	}, nil
}

// DownloadMedia fetches an encrypted media blob from WeChat CDN and decrypts it via AES-128-ECB.
func (c *WeChatClient) DownloadMedia(ctx context.Context, encryptQueryParam, mediaAESKey, topLevelHexKey string) ([]byte, error) {
	param := strings.TrimSpace(encryptQueryParam)
	if param == "" {
		return nil, errors.New("missing encrypt_query_param")
	}
	keyBytes, err := decodeWeChatAESKey(mediaAESKey, topLevelHexKey)
	if err != nil {
		return nil, err
	}
	dlURL := fmt.Sprintf("%s/download?encrypted_query_param=%s", c.CDNBaseURL, url.QueryEscape(param))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download wechat cdn media: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("wechat cdn download HTTP %d", resp.StatusCode)
	}
	cipherBytes, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxFileBytes)+aes.BlockSize))
	if err != nil {
		return nil, err
	}
	plain, err := decryptAES128ECB(cipherBytes, keyBytes)
	if err != nil {
		return nil, fmt.Errorf("decrypt wechat cdn media: %w", err)
	}
	return plain, nil
}

// decodeWeChatAESKey supports WeChat's two AES key encodings:
// 1. top-level 32-char hex string (image_item.aeskey)
// 2. media.aes_key = base64(16 raw bytes) OR base64(32-char ASCII hex string)
func decodeWeChatAESKey(mediaAESKey, topLevelHexKey string) ([]byte, error) {
	if h := strings.TrimSpace(topLevelHexKey); h != "" {
		if raw, err := hex.DecodeString(h); err == nil && len(raw) == 16 {
			return raw, nil
		}
	}
	rawStr := strings.TrimSpace(mediaAESKey)
	if rawStr == "" {
		return nil, errors.New("missing wechat media aes_key")
	}
	// Check if raw hex32 directly.
	if len(rawStr) == 32 {
		if raw, err := hex.DecodeString(rawStr); err == nil && len(raw) == 16 {
			return raw, nil
		}
	}
	decoded, err := base64.StdEncoding.DecodeString(rawStr)
	if err != nil {
		return nil, fmt.Errorf("decode wechat media aes_key base64: %w", err)
	}
	if len(decoded) == 16 {
		return decoded, nil
	}
	if len(decoded) == 32 {
		if raw, err := hex.DecodeString(string(decoded)); err == nil && len(raw) == 16 {
			return raw, nil
		}
	}
	return nil, fmt.Errorf("unexpected wechat aes_key decoded length %d", len(decoded))
}

func encryptAES128ECB(plain, key []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	bs := block.BlockSize()
	pad := bs - (len(plain) % bs)
	padded := make([]byte, len(plain)+pad)
	copy(padded, plain)
	for i := len(plain); i < len(padded); i++ {
		padded[i] = byte(pad)
	}
	out := make([]byte, len(padded))
	for off := 0; off < len(padded); off += bs {
		block.Encrypt(out[off:off+bs], padded[off:off+bs])
	}
	return out, nil
}

func decryptAES128ECB(ciphertext, key []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	bs := block.BlockSize()
	if len(ciphertext) == 0 || len(ciphertext)%bs != 0 {
		return nil, fmt.Errorf("invalid aes-ecb ciphertext length %d", len(ciphertext))
	}
	plain := make([]byte, len(ciphertext))
	for off := 0; off < len(ciphertext); off += bs {
		block.Decrypt(plain[off:off+bs], ciphertext[off:off+bs])
	}
	pad := int(plain[len(plain)-1])
	if pad <= 0 || pad > bs || pad > len(plain) {
		return nil, errors.New("invalid pkcs7 padding")
	}
	for i := len(plain) - pad; i < len(plain); i++ {
		if int(plain[i]) != pad {
			return nil, errors.New("corrupted pkcs7 padding")
		}
	}
	return plain[:len(plain)-pad], nil
}

func splitRunes(s string, maxRunes int) []string {
	if maxRunes <= 0 {
		return []string{s}
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return []string{s}
	}
	var out []string
	for len(runes) > 0 {
		n := maxRunes
		if len(runes) < n {
			n = len(runes)
		}
		out = append(out, string(runes[:n]))
		runes = runes[n:]
	}
	return out
}
