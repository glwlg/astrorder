package audio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const (
	ttsMaxRunes         = 2000
	ttsMaxTimeout       = 30 * time.Second
	ttsAutoCloudTimeout = 15 * time.Second
)

var (
	errTTSUnsupported = errors.New("当前系统暂不支持离线系统语音合成，请配置云端神经语音或启用本地离线语音插件")
	ttsMarkdownLinkRe = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	ttsCodeBlockRe    = regexp.MustCompile("```[\\s\\S]*?```")
	ttsSymbolNoiseRe  = regexp.MustCompile("[`*_#~>|]+")
	ttsWhitespaceRe   = regexp.MustCompile(`\s+`)
)

// TTSRequest represents a JSON payload sent to POST /api/v1/audio/tts.
type TTSRequest struct {
	Text     string  `json:"text"`
	Voice    string  `json:"voice,omitempty"`    // "male" | "female" | "auto" | "kokoro:<sid>" | custom cloud voice
	Rate     float64 `json:"rate,omitempty"`     // playback speed multiplier (0.6..1.8)
	Engine   string  `json:"engine,omitempty"`   // optional override: "auto" | "cloud" | "local" | "system"
	Model    string  `json:"model,omitempty"`    // optional cloud model override
	Language string  `json:"language,omitempty"` // optional cloud language override
}

// TTSSynthesizer synthesizes plain text into WAV audio bytes (kept for test injection & system fallback).
type TTSSynthesizer func(ctx context.Context, text string, voice string, rate float64) ([]byte, error)

// SanitizeTTSText strips markdown formatting and caps length for crisp spoken responses.
func SanitizeTTSText(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = ttsCodeBlockRe.ReplaceAllString(s, " ")
	s = ttsMarkdownLinkRe.ReplaceAllString(s, "$1")
	s = ttsSymbolNoiseRe.ReplaceAllString(s, " ")
	s = ttsWhitespaceRe.ReplaceAllString(s, " ")
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) > ttsMaxRunes {
		s = strings.TrimSpace(string(runes[:ttsMaxRunes])) + "。"
	}
	return s
}

func normalizeTTSVoice(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "female", "f", "woman", "xiaoxiao", "huihui", "yaoyao":
		return "female"
	case "male", "m", "man", "yunxi", "kangkang":
		return "male"
	default:
		return "male"
	}
}

func normalizeTTSRate(rate float64) float64 {
	if rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
		return 1.08
	}
	if rate < 0.6 {
		return 0.6
	}
	if rate > 1.8 {
		return 1.8
	}
	return rate
}

func (s *Service) synthesizeRouted(
	ctx context.Context,
	cfg TTSConfig,
	text string,
	req TTSRequest,
) (audioBytes []byte, contentType string, usedEngine string, usedVoice string, err error) {
	rate := req.Rate
	if rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
		rate = cfg.DefaultRate
	}
	rate = normalizeTTSRate(rate)

	// Honor explicit unit-test hook when configured and no explicit engine override forces cloud/local.
	if s.ttsSynthesize != nil && strings.TrimSpace(req.Engine) == "" && cfg.Engine == TTSEngineAuto && !s.resolveCloudTTS(ctx, cfg).IsConfigured() && (s.localTTS == nil || !s.localTTS.IsReady()) {
		sysV := normalizeTTSVoice(req.Voice)
		wav, synthErr := s.ttsSynthesize(ctx, text, sysV, rate)
		return wav, "audio/wav", TTSEngineSystem, "system:" + sysV, synthErr
	}

	engine := cfg.Engine
	explicitEngine := strings.TrimSpace(req.Engine)
	if explicitEngine != "" {
		engine = normalizeTTSEngine(explicitEngine)
	}

	localReady := s.localTTS != nil && s.localTTS.IsReady()
	sysReady := s.ttsSynthesize != nil || isSystemTTSSupported()

	tryCloud := func() ([]byte, string, string, error) {
		creds := s.resolveCloudTTS(ctx, cfg)
		cloudCtx := ctx
		var cloudCancel context.CancelFunc
		// In auto mode with a fast local/system fallback available, cap cloud TTS wait so an
		// overloaded or unreachable cloud server falls back cleanly instead of hanging 30s.
		if explicitEngine == "" && engine == TTSEngineAuto && (localReady || sysReady) {
			cloudCtx, cloudCancel = context.WithTimeout(ctx, ttsAutoCloudTimeout)
			defer cloudCancel()
		}
		resolvedVoice := resolveCloudVoice(req.Voice, creds, cfg.DefaultVoice)
		b, ct, e := synthesizeCloudTTS(cloudCtx, s.options.HTTPClient, creds, text, req.Voice, cfg.DefaultVoice, rate, req.Model, req.Language)
		return b, ct, resolvedVoice, e
	}
	tryLocal := func() ([]byte, string, string, error) {
		if !localReady {
			return nil, "", "", ErrLocalTTSNotReady
		}
		sid := resolveLocalSpeakerID(req.Voice, cfg)
		wav, lErr := s.localTTS.SynthesizeWAV(ctx, text, sid, rate)
		return wav, "audio/wav", fmt.Sprintf("kokoro:%d", sid), lErr
	}
	trySystem := func() ([]byte, string, string, error) {
		synth := s.ttsSynthesize
		if synth == nil {
			synth = synthesizeSystemTTS
		}
		sysVoice := req.Voice
		if strings.TrimSpace(sysVoice) == "" || strings.EqualFold(strings.TrimSpace(sysVoice), "auto") {
			sysVoice = cfg.DefaultVoice
		}
		normV := normalizeTTSVoice(sysVoice)
		wav, sErr := synth(ctx, text, normV, rate)
		return wav, "audio/wav", "system:" + normV, sErr
	}

	// If caller explicitly requests a specific engine (e.g. Settings preview button), do not silently mask errors.
	if explicitEngine != "" && engine != TTSEngineAuto {
		switch engine {
		case TTSEngineCloud:
			b, ct, v, e := tryCloud()
			return b, ct, TTSEngineCloud, v, e
		case TTSEngineLocal:
			b, ct, v, e := tryLocal()
			return b, ct, TTSEngineLocal, v, e
		case TTSEngineSystem:
			b, ct, v, e := trySystem()
			return b, ct, TTSEngineSystem, v, e
		}
	}

	// Build prioritized fallback chain based on configured engine mode.
	type candidate struct {
		name string
		run  func() ([]byte, string, string, error)
		ok   bool
	}
	cloudCreds := s.resolveCloudTTS(ctx, cfg)

	var chain []candidate
	switch engine {
	case TTSEngineCloud:
		chain = []candidate{
			{TTSEngineCloud, tryCloud, cloudCreds.IsConfigured()},
			{TTSEngineLocal, tryLocal, localReady},
			{TTSEngineSystem, trySystem, sysReady},
		}
	case TTSEngineLocal:
		chain = []candidate{
			{TTSEngineLocal, tryLocal, localReady},
			{TTSEngineCloud, tryCloud, cloudCreds.IsConfigured()},
			{TTSEngineSystem, trySystem, sysReady},
		}
	case TTSEngineSystem:
		chain = []candidate{
			{TTSEngineSystem, trySystem, sysReady},
		}
	default: // TTSEngineAuto
		chain = []candidate{
			{TTSEngineCloud, tryCloud, cloudCreds.IsConfigured()},
			{TTSEngineLocal, tryLocal, localReady},
			{TTSEngineSystem, trySystem, sysReady},
		}
	}

	var lastErr error
	for _, c := range chain {
		if !c.ok {
			continue
		}
		b, ct, v, e := c.run()
		if e == nil && len(b) > 0 {
			return b, ct, c.name, v, nil
		}
		lastErr = e
	}
	if lastErr != nil {
		return nil, "", "", "", lastErr
	}
	return nil, "", "", "", errTTSUnsupported
}

func (s *Service) handleTTS(w http.ResponseWriter, r *http.Request) {
	if s.authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := s.authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}
	var req TTSRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	cleanText := SanitizeTTSText(req.Text)
	if cleanText == "" {
		writeJSONError(w, http.StatusBadRequest, "text is required")
		return
	}

	cfg, _ := LoadTTSConfig(r.Context(), s.options.Store)
	ctx, cancel := context.WithTimeout(r.Context(), ttsMaxTimeout)
	defer cancel()

	audioBytes, contentType, usedEngine, usedVoice, err := s.synthesizeRouted(ctx, cfg, cleanText, req)
	if err != nil {
		if errors.Is(err, errTTSUnsupported) {
			writeJSONError(w, http.StatusNotImplemented, err.Error())
			return
		}
		if errors.Is(err, ErrLocalTTSNotReady) {
			writeJSONError(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(audioBytes) == 0 {
		writeJSONError(w, http.StatusInternalServerError, "empty audio output")
		return
	}
	if contentType == "" {
		contentType = "audio/wav"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	if usedEngine != "" {
		w.Header().Set("X-Astrorder-TTS-Engine", usedEngine)
	}
	if usedVoice != "" {
		w.Header().Set("X-Astrorder-TTS-Voice", usedVoice)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(audioBytes)
}

func (s *Service) handleTTSConfigGet(w http.ResponseWriter, r *http.Request) {
	if s.authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := s.authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}
	cfg, err := LoadTTSConfig(r.Context(), s.options.Store)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, fmt.Sprintf("读取语音合成配置失败: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, s.buildPublicTTSConfig(r.Context(), cfg))
}

func (s *Service) handleTTSConfigPut(w http.ResponseWriter, r *http.Request) {
	if s.authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := s.authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}
	var patch TTSConfigPatch
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&patch); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	cur, err := LoadTTSConfig(r.Context(), s.options.Store)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, fmt.Sprintf("读取语音合成配置失败: %v", err))
		return
	}
	next, err := applyTTSConfigPatch(cur, patch)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	saved, err := SaveTTSConfig(r.Context(), s.options.Store, next)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, fmt.Sprintf("保存语音合成配置失败: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, s.buildPublicTTSConfig(r.Context(), saved))
}

func (s *Service) handleTTSPluginGet(w http.ResponseWriter, r *http.Request) {
	if s.authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := s.authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}
	if s.localTTS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "本地语音合成引擎不可用")
		return
	}
	writeJSON(w, http.StatusOK, s.localTTS.Status())
}

func (s *Service) handleTTSPluginPut(w http.ResponseWriter, r *http.Request) {
	if s.authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := s.authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}
	if s.localTTS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "本地语音合成引擎不可用")
		return
	}
	var payload struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4*1024)).Decode(&payload); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if payload.Enabled {
		if err := s.localTTS.Enable(false, true); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
	} else {
		if err := s.localTTS.Disable(); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, s.localTTS.Status())
}
