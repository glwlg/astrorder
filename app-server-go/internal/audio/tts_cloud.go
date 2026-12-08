package audio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const ttsCloudMaxAudioBytes = 16 * 1024 * 1024

func resolveCloudVoice(reqVoice string, creds resolvedCloudTTS, defaultVoice string) string {
	raw := strings.TrimSpace(reqVoice)
	lower := strings.ToLower(raw)

	// Explicit custom voice name (e.g. "Serena", "Ethan", "alloy", "cosyvoice-longxiaochun")
	// passes through directly unless it's a generic selector or local-only "kokoro:<sid>".
	if raw != "" && lower != "auto" && lower != "male" && lower != "female" && !strings.HasPrefix(lower, "kokoro:") {
		return raw
	}

	if lower == "" || lower == "auto" {
		if creds.Voice != "" {
			return creds.Voice
		}
		lower = strings.ToLower(strings.TrimSpace(defaultVoice))
	}

	switch lower {
	case "female", "f", "woman", "xiaoxiao", "huihui", "yaoyao":
		if creds.FemaleVoice != "" {
			return creds.FemaleVoice
		}
		if creds.Voice != "" {
			return creds.Voice
		}
		return "alloy"
	case "male", "m", "man", "yunxi", "kangkang":
		if creds.MaleVoice != "" {
			return creds.MaleVoice
		}
		if creds.Voice != "" {
			return creds.Voice
		}
		return "echo"
	default:
		if creds.Voice != "" {
			return creds.Voice
		}
		return "alloy"
	}
}

func sniffAudioContentType(headerCT string, body []byte, requestedFormat string) string {
	ct := strings.TrimSpace(strings.Split(headerCT, ";")[0])
	lowerCT := strings.ToLower(ct)
	if strings.HasPrefix(lowerCT, "audio/") {
		return ct
	}
	if len(body) >= 4 {
		if bytes.HasPrefix(body, []byte("RIFF")) {
			return "audio/wav"
		}
		if bytes.HasPrefix(body, []byte("ID3")) || (body[0] == 0xFF && (body[1]&0xE0) == 0xE0) {
			return "audio/mpeg"
		}
		if bytes.HasPrefix(body, []byte("OggS")) {
			return "audio/ogg"
		}
		if bytes.HasPrefix(body, []byte("fLaC")) {
			return "audio/flac"
		}
	}
	switch strings.ToLower(strings.TrimSpace(requestedFormat)) {
	case "wav":
		return "audio/wav"
	case "opus", "ogg":
		return "audio/ogg"
	case "flac":
		return "audio/flac"
	case "aac":
		return "audio/aac"
	default:
		return "audio/mpeg"
	}
}

func extractUpstreamErrorMessage(body []byte) string {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return ""
	}
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err == nil {
		if e, ok := obj["error"].(map[string]any); ok {
			if msg, ok := e["message"].(string); ok && strings.TrimSpace(msg) != "" {
				return strings.TrimSpace(msg)
			}
		}
		if msg, ok := obj["message"].(string); ok && strings.TrimSpace(msg) != "" {
			return strings.TrimSpace(msg)
		}
		if detail, ok := obj["detail"].(string); ok && strings.TrimSpace(detail) != "" {
			return strings.TrimSpace(detail)
		}
	}
	if len(trimmed) > 240 {
		return trimmed[:240] + "…"
	}
	return trimmed
}

func synthesizeCloudTTS(
	ctx context.Context,
	client *http.Client,
	creds resolvedCloudTTS,
	text string,
	reqVoice string,
	defaultVoice string,
	rate float64,
	modelOverride string,
	langOverride string,
) ([]byte, string, error) {
	if !creds.IsConfigured() {
		return nil, "", errors.New("未配置云端语音合成接口地址")
	}

	model := strings.TrimSpace(modelOverride)
	if model == "" {
		model = strings.TrimSpace(creds.Model)
	}
	if model == "" {
		model = "tts-1"
	}
	voice := resolveCloudVoice(reqVoice, creds, defaultVoice)
	lang := strings.TrimSpace(langOverride)
	if lang == "" {
		lang = strings.TrimSpace(creds.Language)
	}

	payload := map[string]any{
		"model": model,
		"input": text,
		"voice": voice,
		"speed": rate,
	}
	if lang != "" {
		payload["language"] = lang
	}
	if creds.Format != "" {
		payload["response_format"] = creds.Format
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, "", fmt.Errorf("encode cloud tts request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, creds.Endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, "", fmt.Errorf("build cloud tts request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "audio/*, application/octet-stream")
	if creds.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+creds.APIKey)
	}

	httpClient := client
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("云端语音合成请求失败: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, ttsCloudMaxAudioBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("读取云端语音响应失败: %w", err)
	}
	if len(raw) > ttsCloudMaxAudioBytes {
		return nil, "", errors.New("云端语音合成返回音频体积超过限制")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail := extractUpstreamErrorMessage(raw)
		if detail != "" {
			return nil, "", fmt.Errorf("云端语音合成返回 %d: %s", resp.StatusCode, detail)
		}
		return nil, "", fmt.Errorf("云端语音合成返回 HTTP %d", resp.StatusCode)
	}
	if len(raw) == 0 {
		return nil, "", errors.New("云端语音合成返回空音频")
	}

	ct := sniffAudioContentType(resp.Header.Get("Content-Type"), raw, creds.Format)
	return raw, ct, nil
}
