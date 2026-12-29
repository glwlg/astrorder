package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/store"
)

const (
	DefaultJevURL   = "https://api.typesafe.ai/v1/systemone"
	DefaultJevModel = "jev-latest"
	defaultJevURL   = DefaultJevURL
)

// LLMConfig holds resolved model configuration for browser engines.
type LLMConfig struct {
	BaseURL   string `json:"base_url"`
	APIKey    string `json:"api_key"`
	Model     string `json:"model"`
	Reasoning string `json:"reasoning"`
	Protocol  string `json:"protocol,omitempty"`
}

// GetJevKey retrieves the configured System One API key from store or env.
func GetJevKey(ctx context.Context, st *store.Store) string {
	if st != nil {
		pref, err := st.GetPreference(ctx, "services:jev_api_key")
		if err == nil && pref.Exists {
			if s, ok := pref.Value.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	if env := os.Getenv("JEV_API_KEY"); strings.TrimSpace(env) != "" {
		return strings.TrimSpace(env)
	}
	if env := os.Getenv("TYPESAFE_API_KEY"); strings.TrimSpace(env) != "" {
		return strings.TrimSpace(env)
	}
	return ""
}

// GetLLMConfig retrieves the default LLM configuration via aiprovider (with legacy services:llm fallback).
func GetLLMConfig(ctx context.Context, st *store.Store) LLMConfig {
	resolved := aiprovider.ResolveDefault(ctx, st)
	return LLMConfig{
		BaseURL:   strings.TrimSpace(resolved.BaseURL),
		APIKey:    strings.TrimSpace(resolved.APIKey),
		Model:     strings.TrimSpace(resolved.Model),
		Reasoning: strings.TrimSpace(resolved.Reasoning),
		Protocol:  strings.TrimSpace(resolved.Protocol),
	}
}

// BrowserTaskRequest contains options for running a browser task.
type BrowserTaskRequest struct {
	URL               string            `json:"url"`
	Goal              string            `json:"goal"`
	Inputs            map[string]string `json:"inputs,omitempty"`
	MaxSteps          int               `json:"max_steps,omitempty"`
	Reset             bool              `json:"reset,omitempty"`
	NoAdopt           bool              `json:"no_adopt,omitempty"`
	IncludeScreenshot bool              `json:"include_screenshot,omitempty"`
	SessionKey        string            `json:"session_key"`
}

// BrowserTaskResult contains result of a browser task execution.
type BrowserTaskResult struct {
	OK                 bool             `json:"ok"`
	Status             string           `json:"status"`
	BrowserSession     string           `json:"browser_session,omitempty"`
	Resumed            bool             `json:"resumed"`
	Adopted            bool             `json:"adopted,omitempty"`
	URL                string           `json:"url"`
	Title              string           `json:"title"`
	VisibleText        string           `json:"visible_text"`
	Answer             string           `json:"answer,omitempty"`
	ConsoleErrors      []string         `json:"console_errors"`
	Steps              []map[string]any `json:"steps"`
	ElapsedMS          int64            `json:"elapsed_ms"`
	ScreenshotRevision int64            `json:"screenshot_revision,omitempty"`
	SessionKey         string           `json:"session_key"`
	Screenshot         string            `json:"screenshot,omitempty"`
	MimeType           string            `json:"mime_type,omitempty"`
	VisualGuard        any               `json:"visual_guard,omitempty"`
	Redaction          *RedactionSummary `json:"redaction,omitempty"`
}

// JevPlanner invokes the System One endpoint for service operations.
type JevPlanner struct {
	Client   *http.Client
	JevKey   string
	JevURL   string
	JevModel string
}

// InvokeJevHTTP makes the HTTP call to the System One endpoint (text-only state).
func (p *JevPlanner) InvokeJevHTTP(ctx context.Context, state any, questions map[string]any) (map[string]any, error) {
	return p.InvokeJevHTTPWithImages(ctx, state, nil, questions)
}

// InvokeJevHTTPWithImages makes a multimodal HTTP call to the System One endpoint.
// Each entry in images must be a data URI ("data:image/<fmt>;base64,...") or URL
// accepted by the configured System One / Magpie gateway.
func (p *JevPlanner) InvokeJevHTTPWithImages(ctx context.Context, state any, images []string, questions map[string]any) (map[string]any, error) {
	endpoint, model := strings.TrimSpace(p.JevURL), strings.TrimSpace(p.JevModel)
	if endpoint == "" {
		endpoint = DefaultJevURL
	}
	if model == "" {
		model = DefaultJevModel
	}
	if strings.TrimSpace(p.JevKey) == "" && !aiprovider.IsPrivateEndpoint(endpoint) {
		return nil, errors.New("决策模型 API Key 未配置，请在设置中配置独立决策模型 API Key。")
	}

	client := p.Client
	if client == nil {
		client = &http.Client{Timeout: 25 * time.Second}
	}
	// A gateway redirect must never forward its credential to another endpoint.
	requestClient := *client
	requestClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	cleanImages := make([]string, 0, len(images))
	for _, img := range images {
		if trimmed := strings.TrimSpace(img); trimmed != "" {
			cleanImages = append(cleanImages, trimmed)
		}
	}

	payload := map[string]any{
		"model":     model,
		"state":     state,
		"questions": questions,
	}
	if len(cleanImages) > 0 {
		payload["images"] = cleanImages
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal System One request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if key := strings.TrimSpace(p.JevKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	req.Header.Set("Content-Type", "application/json")
	if len(cleanImages) > 0 {
		req.Header.Set("TypeSafe-Danger-Zone-Images", "true")
	}

	resp, err := requestClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("System One API 网络异常: %w", err)
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 16000001))
	if err != nil {
		return nil, fmt.Errorf("read System One response: %w", err)
	}
	if len(bodyBytes) > 16000000 {
		return nil, errors.New("System One response exceeds size limit")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("System One API 调用失败 (%d): %s", resp.StatusCode, string(bodyBytes))
	}

	var res map[string]any
	dec := json.NewDecoder(bytes.NewReader(bodyBytes))
	dec.UseNumber()
	if err := dec.Decode(&res); err != nil {
		return nil, fmt.Errorf("decode System One response: %w", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, errors.New("decode System One response: unexpected trailing json data")
	}
	return res, nil
}
