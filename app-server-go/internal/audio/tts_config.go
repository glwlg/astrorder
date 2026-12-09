package audio

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"strconv"
	"strings"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/store"
)

const (
	PrefTTSConfig = "audio:tts:config"

	TTSEngineAuto   = "auto"
	TTSEngineCloud  = "cloud"
	TTSEngineLocal  = "local"
	TTSEngineSystem = "system"

	DefaultKokoroFemaleSID = 3  // zf_001
	DefaultKokoroMaleSID   = 58 // zm_009
)

// TTSVoicePreset describes a built-in speaker preset exposed to the UI.
type TTSVoicePreset struct {
	ID     string `json:"id"`
	SID    int    `json:"sid"`
	Name   string `json:"name"`
	Gender string `json:"gender"` // "female" | "male"
	Style  string `json:"style"`
}

// CuratedLocalTTSVoices returns all 100 Mandarin Chinese voices from kokoro-multi-lang-v1_1
// (55 female zf_* + 45 male zm_*), placing auditioned warm/gentle voices first while strictly
// matching the embedded ONNX metadata `id2speaker` table (103 speakers total).
func CuratedLocalTTSVoices() []TTSVoicePreset {
	curated := []TTSVoicePreset{
		// Top auditioned gentle & warm female voices
		{ID: "kokoro:15", SID: 15, Name: "温婉治愈女声 (zf_022)", Gender: "female", Style: "柔和轻暖 · 温柔推荐"},
		{ID: "kokoro:31", SID: 31, Name: "轻柔慢语女声 (zf_048)", Gender: "female", Style: "舒缓细腻 · 温柔推荐"},
		{ID: "kokoro:5", SID: 5, Name: "甜柔软暖女声 (zf_003)", Gender: "female", Style: "软暖不刺耳 · 温柔推荐"},
		{ID: "kokoro:7", SID: 7, Name: "轻甜温柔女声 (zf_005)", Gender: "female", Style: "软糯亲切 · 温柔推荐"},
		{ID: "kokoro:8", SID: 8, Name: "舒缓温润女声 (zf_006)", Gender: "female", Style: "温和沉静 · 温柔推荐"},
		{ID: "kokoro:56", SID: 56, Name: "温柔知性女声 (zf_094)", Gender: "female", Style: "自然松弛"},
		// Classic curated female voices
		{ID: "kokoro:3", SID: 3, Name: "温润女声 (zf_001)", Gender: "female", Style: "自然清晰"},
		{ID: "kokoro:4", SID: 4, Name: "清亮女声 (zf_002)", Gender: "female", Style: "明快利落"},
		{ID: "kokoro:10", SID: 10, Name: "知性女声 (zf_008)", Gender: "female", Style: "沉静稳重"},
		{ID: "kokoro:12", SID: 12, Name: "柔和女声 (zf_018)", Gender: "female", Style: "亲切舒缓"},
		{ID: "kokoro:20", SID: 20, Name: "明朗女声 (zf_028)", Gender: "female", Style: "清脆自然"},
		// Curated male voices
		{ID: "kokoro:58", SID: 58, Name: "沉稳男声 (zm_009)", Gender: "male", Style: "自然清晰 · 推荐男声"},
		{ID: "kokoro:59", SID: 59, Name: "播报男声 (zm_010)", Gender: "male", Style: "标准端庄"},
		{ID: "kokoro:64", SID: 64, Name: "磁性男声 (zm_015)", Gender: "male", Style: "低沉厚实"},
		{ID: "kokoro:66", SID: 66, Name: "亲和男声 (zm_020)", Gender: "male", Style: "轻松对话"},
		{ID: "kokoro:69", SID: 69, Name: "清爽男声 (zm_030)", Gender: "male", Style: "干练明朗"},
	}

	// Exact id2speaker table embedded in kokoro-multi-lang-v1_1/model.onnx (SID 3..102).
	allChineseSpeakers := []struct {
		sid    int
		code   string
		gender string
	}{
		{3, "zf_001", "female"}, {4, "zf_002", "female"}, {5, "zf_003", "female"}, {6, "zf_004", "female"},
		{7, "zf_005", "female"}, {8, "zf_006", "female"}, {9, "zf_007", "female"}, {10, "zf_008", "female"},
		{11, "zf_017", "female"}, {12, "zf_018", "female"}, {13, "zf_019", "female"}, {14, "zf_021", "female"},
		{15, "zf_022", "female"}, {16, "zf_023", "female"}, {17, "zf_024", "female"}, {18, "zf_026", "female"},
		{19, "zf_027", "female"}, {20, "zf_028", "female"}, {21, "zf_032", "female"}, {22, "zf_036", "female"},
		{23, "zf_038", "female"}, {24, "zf_039", "female"}, {25, "zf_040", "female"}, {26, "zf_042", "female"},
		{27, "zf_043", "female"}, {28, "zf_044", "female"}, {29, "zf_046", "female"}, {30, "zf_047", "female"},
		{31, "zf_048", "female"}, {32, "zf_049", "female"}, {33, "zf_051", "female"}, {34, "zf_059", "female"},
		{35, "zf_060", "female"}, {36, "zf_067", "female"}, {37, "zf_070", "female"}, {38, "zf_071", "female"},
		{39, "zf_072", "female"}, {40, "zf_073", "female"}, {41, "zf_074", "female"}, {42, "zf_075", "female"},
		{43, "zf_076", "female"}, {44, "zf_077", "female"}, {45, "zf_078", "female"}, {46, "zf_079", "female"},
		{47, "zf_083", "female"}, {48, "zf_084", "female"}, {49, "zf_085", "female"}, {50, "zf_086", "female"},
		{51, "zf_087", "female"}, {52, "zf_088", "female"}, {53, "zf_090", "female"}, {54, "zf_092", "female"},
		{55, "zf_093", "female"}, {56, "zf_094", "female"}, {57, "zf_099", "female"},
		{58, "zm_009", "male"}, {59, "zm_010", "male"}, {60, "zm_011", "male"}, {61, "zm_012", "male"},
		{62, "zm_013", "male"}, {63, "zm_014", "male"}, {64, "zm_015", "male"}, {65, "zm_016", "male"},
		{66, "zm_020", "male"}, {67, "zm_025", "male"}, {68, "zm_029", "male"}, {69, "zm_030", "male"},
		{70, "zm_031", "male"}, {71, "zm_033", "male"}, {72, "zm_034", "male"}, {73, "zm_035", "male"},
		{74, "zm_037", "male"}, {75, "zm_041", "male"}, {76, "zm_045", "male"}, {77, "zm_050", "male"},
		{78, "zm_052", "male"}, {79, "zm_053", "male"}, {80, "zm_054", "male"}, {81, "zm_055", "male"},
		{82, "zm_056", "male"}, {83, "zm_057", "male"}, {84, "zm_058", "male"}, {85, "zm_061", "male"},
		{86, "zm_062", "male"}, {87, "zm_063", "male"}, {88, "zm_064", "male"}, {89, "zm_065", "male"},
		{90, "zm_066", "male"}, {91, "zm_068", "male"}, {92, "zm_069", "male"}, {93, "zm_080", "male"},
		{94, "zm_081", "male"}, {95, "zm_082", "male"}, {96, "zm_089", "male"}, {97, "zm_091", "male"},
		{98, "zm_095", "male"}, {99, "zm_096", "male"}, {100, "zm_097", "male"}, {101, "zm_098", "male"},
		{102, "zm_100", "male"},
	}

	seen := make(map[int]bool, len(curated))
	for _, v := range curated {
		seen[v.SID] = true
	}
	out := make([]TTSVoicePreset, 0, len(allChineseSpeakers))
	out = append(out, curated...)
	for _, sp := range allChineseSpeakers {
		if seen[sp.sid] {
			continue
		}
		label := "更多女声"
		if sp.gender == "male" {
			label = "更多男声"
		}
		out = append(out, TTSVoicePreset{
			ID:     "kokoro:" + strconv.Itoa(sp.sid),
			SID:    sp.sid,
			Name:   label + " (" + sp.code + ")",
			Gender: sp.gender,
			Style:  "Kokoro 中文音色 #" + strconv.Itoa(sp.sid),
		})
	}
	return out
}

// TTSConfig is the durable configuration persisted in workspace_preferences.
type TTSConfig struct {
	Engine string `json:"engine"` // auto | cloud | local | system

	// Cloud OpenAI-compatible /v1/audio/speech configuration
	CloudProviderID  string `json:"cloud_provider_id,omitempty"`
	CloudBaseURL     string `json:"cloud_base_url,omitempty"`
	CloudAPIKey      string `json:"cloud_api_key,omitempty"`
	CloudModel       string `json:"cloud_model,omitempty"`
	CloudVoice       string `json:"cloud_voice,omitempty"`
	CloudMaleVoice   string `json:"cloud_male_voice,omitempty"`
	CloudFemaleVoice string `json:"cloud_female_voice,omitempty"`
	CloudLanguage    string `json:"cloud_language,omitempty"`
	CloudFormat      string `json:"cloud_format,omitempty"`

	// Local Sherpa-ONNX Kokoro v1.1-zh speaker IDs
	LocalMaleSID   int `json:"local_male_sid"`
	LocalFemaleSID int `json:"local_female_sid"`

	// Global defaults
	DefaultVoice string  `json:"default_voice"`
	DefaultRate  float64 `json:"default_rate"`
}

// TTSConfigPatch is accepted by PUT /api/v1/audio/tts-config.
type TTSConfigPatch struct {
	Engine           *string  `json:"engine,omitempty"`
	CloudProviderID  *string  `json:"cloud_provider_id,omitempty"`
	CloudBaseURL     *string  `json:"cloud_base_url,omitempty"`
	CloudAPIKey      *string  `json:"cloud_api_key,omitempty"`
	ClearCloudAPIKey bool     `json:"clear_cloud_api_key,omitempty"`
	CloudModel       *string  `json:"cloud_model,omitempty"`
	CloudVoice       *string  `json:"cloud_voice,omitempty"`
	CloudMaleVoice   *string  `json:"cloud_male_voice,omitempty"`
	CloudFemaleVoice *string  `json:"cloud_female_voice,omitempty"`
	CloudLanguage    *string  `json:"cloud_language,omitempty"`
	CloudFormat      *string  `json:"cloud_format,omitempty"`
	LocalMaleSID     *int     `json:"local_male_sid,omitempty"`
	LocalFemaleSID   *int     `json:"local_female_sid,omitempty"`
	DefaultVoice     *string  `json:"default_voice,omitempty"`
	DefaultRate      *float64 `json:"default_rate,omitempty"`
}

// PublicTTSConfig is the secret-masked representation returned to browsers.
type PublicTTSConfig struct {
	Engine            string           `json:"engine"`
	EffectiveEngine   string           `json:"effective_engine"`
	CloudConfigured   bool             `json:"cloud_configured"`
	CloudProviderID   string           `json:"cloud_provider_id,omitempty"`
	CloudProviderName string           `json:"cloud_provider_name,omitempty"`
	CloudBaseURL      string           `json:"cloud_base_url,omitempty"`
	CloudAPIKeySet    bool             `json:"cloud_api_key_set"`
	CloudAPIKeyMasked string           `json:"cloud_api_key_masked,omitempty"`
	CloudModel        string           `json:"cloud_model,omitempty"`
	CloudVoice        string           `json:"cloud_voice,omitempty"`
	CloudMaleVoice    string           `json:"cloud_male_voice,omitempty"`
	CloudFemaleVoice  string           `json:"cloud_female_voice,omitempty"`
	CloudLanguage     string           `json:"cloud_language,omitempty"`
	CloudFormat       string           `json:"cloud_format,omitempty"`
	LocalMaleSID      int              `json:"local_male_sid"`
	LocalFemaleSID    int              `json:"local_female_sid"`
	DefaultVoice      string           `json:"default_voice"`
	DefaultRate       float64          `json:"default_rate"`
	LocalPlugin       map[string]any   `json:"local_plugin"`
	LocalVoices       []TTSVoicePreset `json:"local_voices"`
	SystemSupported   bool             `json:"system_supported"`
}

type resolvedCloudTTS struct {
	ProviderID   string
	ProviderName string
	Endpoint     string
	APIKey       string
	Model        string
	Voice        string
	MaleVoice    string
	FemaleVoice  string
	Language     string
	Format       string
}

func (r resolvedCloudTTS) IsConfigured() bool {
	return strings.TrimSpace(r.Endpoint) != ""
}

func DefaultTTSConfig() TTSConfig {
	return TTSConfig{
		Engine:         TTSEngineAuto,
		LocalMaleSID:   DefaultKokoroMaleSID,
		LocalFemaleSID: DefaultKokoroFemaleSID,
		DefaultVoice:   "female",
		DefaultRate:    1.05,
	}
}

func normalizeTTSEngine(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case TTSEngineAuto:
		return TTSEngineAuto
	case TTSEngineCloud:
		return TTSEngineCloud
	case TTSEngineLocal:
		return TTSEngineLocal
	case TTSEngineSystem:
		return TTSEngineSystem
	default:
		return TTSEngineAuto
	}
}

func normalizeTTSConfig(in TTSConfig) TTSConfig {
	def := DefaultTTSConfig()
	in.Engine = normalizeTTSEngine(in.Engine)
	in.CloudProviderID = strings.TrimSpace(in.CloudProviderID)
	in.CloudBaseURL = strings.TrimRight(strings.TrimSpace(in.CloudBaseURL), "/")
	in.CloudAPIKey = strings.TrimSpace(in.CloudAPIKey)
	in.CloudModel = strings.TrimSpace(in.CloudModel)
	in.CloudVoice = strings.TrimSpace(in.CloudVoice)
	in.CloudMaleVoice = strings.TrimSpace(in.CloudMaleVoice)
	in.CloudFemaleVoice = strings.TrimSpace(in.CloudFemaleVoice)
	in.CloudLanguage = strings.TrimSpace(in.CloudLanguage)
	in.CloudFormat = strings.ToLower(strings.TrimSpace(in.CloudFormat))
	switch in.CloudFormat {
	case "", "mp3", "wav", "opus", "aac", "flac", "pcm":
	default:
		in.CloudFormat = ""
	}
	if in.LocalMaleSID < 0 || in.LocalMaleSID > 255 {
		in.LocalMaleSID = def.LocalMaleSID
	}
	if in.LocalFemaleSID < 0 || in.LocalFemaleSID > 255 {
		in.LocalFemaleSID = def.LocalFemaleSID
	}
	in.DefaultVoice = strings.TrimSpace(in.DefaultVoice)
	if in.DefaultVoice == "" {
		in.DefaultVoice = def.DefaultVoice
	}
	if in.DefaultRate <= 0 || math.IsNaN(in.DefaultRate) || math.IsInf(in.DefaultRate, 0) {
		in.DefaultRate = def.DefaultRate
	} else {
		in.DefaultRate = normalizeTTSRate(in.DefaultRate)
	}
	return in
}

func validateCloudTTSURL(raw string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return "", nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", errors.New("云端语音接口地址必须是完整的 http 或 https 地址")
	}
	return trimmed, nil
}

// resolveCloudTTSEndpoint normalizes base URLs into a concrete OpenAI-compatible /audio/speech URL.
// Accepts:
//   - http://host:4000/v1/audio/speech (kept verbatim)
//   - https://api.openai.com/v1        -> https://api.openai.com/v1/audio/speech
//   - http://host:4000                 -> http://host:4000/v1/audio/speech
func resolveCloudTTSEndpoint(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if strings.HasSuffix(lower, "/audio/speech") {
		return trimmed
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return trimmed + "/v1/audio/speech"
	}
	p := strings.TrimRight(parsed.Path, "/")
	if p == "" {
		return trimmed + "/v1/audio/speech"
	}
	return trimmed + "/audio/speech"
}

func LoadTTSConfig(ctx context.Context, st *store.Store) (TTSConfig, error) {
	cfg := DefaultTTSConfig()
	if st == nil {
		return cfg, nil
	}
	pref, err := st.GetPreference(ctx, PrefTTSConfig)
	if err != nil {
		return cfg, err
	}
	if !pref.Exists || pref.Value == nil {
		return cfg, nil
	}
	raw, err := json.Marshal(pref.Value)
	if err != nil {
		return cfg, nil
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return DefaultTTSConfig(), nil
	}
	return normalizeTTSConfig(cfg), nil
}

func SaveTTSConfig(ctx context.Context, st *store.Store, cfg TTSConfig) (TTSConfig, error) {
	clean := normalizeTTSConfig(cfg)
	if _, err := validateCloudTTSURL(clean.CloudBaseURL); err != nil {
		return clean, err
	}
	if st == nil {
		return clean, nil
	}
	if err := st.SetPreference(ctx, PrefTTSConfig, clean, true); err != nil {
		return clean, err
	}
	return clean, nil
}

func applyTTSConfigPatch(cur TTSConfig, patch TTSConfigPatch) (TTSConfig, error) {
	next := cur
	if patch.Engine != nil {
		next.Engine = normalizeTTSEngine(*patch.Engine)
	}
	if patch.CloudProviderID != nil {
		next.CloudProviderID = strings.TrimSpace(*patch.CloudProviderID)
	}
	if patch.CloudBaseURL != nil {
		validated, err := validateCloudTTSURL(*patch.CloudBaseURL)
		if err != nil {
			return next, err
		}
		next.CloudBaseURL = validated
	}
	if patch.ClearCloudAPIKey {
		next.CloudAPIKey = ""
	} else if patch.CloudAPIKey != nil {
		trimmed := strings.TrimSpace(*patch.CloudAPIKey)
		if trimmed != "" {
			next.CloudAPIKey = trimmed
		}
	}
	if patch.CloudModel != nil {
		next.CloudModel = strings.TrimSpace(*patch.CloudModel)
	}
	if patch.CloudVoice != nil {
		next.CloudVoice = strings.TrimSpace(*patch.CloudVoice)
	}
	if patch.CloudMaleVoice != nil {
		next.CloudMaleVoice = strings.TrimSpace(*patch.CloudMaleVoice)
	}
	if patch.CloudFemaleVoice != nil {
		next.CloudFemaleVoice = strings.TrimSpace(*patch.CloudFemaleVoice)
	}
	if patch.CloudLanguage != nil {
		next.CloudLanguage = strings.TrimSpace(*patch.CloudLanguage)
	}
	if patch.CloudFormat != nil {
		next.CloudFormat = strings.TrimSpace(*patch.CloudFormat)
	}
	if patch.LocalMaleSID != nil {
		next.LocalMaleSID = *patch.LocalMaleSID
	}
	if patch.LocalFemaleSID != nil {
		next.LocalFemaleSID = *patch.LocalFemaleSID
	}
	if patch.DefaultVoice != nil {
		next.DefaultVoice = strings.TrimSpace(*patch.DefaultVoice)
	}
	if patch.DefaultRate != nil {
		next.DefaultRate = *patch.DefaultRate
	}
	return normalizeTTSConfig(next), nil
}

func (s *Service) resolveCloudTTS(ctx context.Context, cfg TTSConfig) resolvedCloudTTS {
	res := resolvedCloudTTS{
		ProviderID:  cfg.CloudProviderID,
		Endpoint:    resolveCloudTTSEndpoint(cfg.CloudBaseURL),
		APIKey:      cfg.CloudAPIKey,
		Model:       cfg.CloudModel,
		Voice:       cfg.CloudVoice,
		MaleVoice:   cfg.CloudMaleVoice,
		FemaleVoice: cfg.CloudFemaleVoice,
		Language:    cfg.CloudLanguage,
		Format:      cfg.CloudFormat,
	}
	if cfg.CloudProviderID != "" && s != nil && s.options.Store != nil {
		if aiCfg, err := aiprovider.LoadConfig(ctx, s.options.Store); err == nil {
			for _, p := range aiCfg.Providers {
				if p.ID == cfg.CloudProviderID {
					res.ProviderName = p.Name
					if res.Endpoint == "" && strings.TrimSpace(p.BaseURL) != "" {
						res.Endpoint = resolveCloudTTSEndpoint(p.BaseURL)
					}
					if res.APIKey == "" && strings.TrimSpace(p.APIKey) != "" {
						res.APIKey = strings.TrimSpace(p.APIKey)
					}
					break
				}
			}
		}
	}
	return res
}

func (s *Service) buildPublicTTSConfig(ctx context.Context, cfg TTSConfig) PublicTTSConfig {
	resolved := s.resolveCloudTTS(ctx, cfg)
	var localStatus map[string]any
	localReady := false
	if s != nil && s.localTTS != nil {
		localStatus = s.localTTS.Status()
		localReady = s.localTTS.IsReady()
	}
	sysSupported := isSystemTTSSupported()

	effective := "none"
	switch cfg.Engine {
	case TTSEngineCloud:
		if resolved.IsConfigured() {
			effective = TTSEngineCloud
		} else if localReady {
			effective = TTSEngineLocal
		} else if sysSupported {
			effective = TTSEngineSystem
		}
	case TTSEngineLocal:
		if localReady {
			effective = TTSEngineLocal
		} else if resolved.IsConfigured() {
			effective = TTSEngineCloud
		} else if sysSupported {
			effective = TTSEngineSystem
		}
	case TTSEngineSystem:
		if sysSupported {
			effective = TTSEngineSystem
		}
	default: // auto
		if resolved.IsConfigured() {
			effective = TTSEngineCloud
		} else if localReady {
			effective = TTSEngineLocal
		} else if sysSupported {
			effective = TTSEngineSystem
		}
	}

	return PublicTTSConfig{
		Engine:            cfg.Engine,
		EffectiveEngine:   effective,
		CloudConfigured:   resolved.IsConfigured(),
		CloudProviderID:   cfg.CloudProviderID,
		CloudProviderName: resolved.ProviderName,
		CloudBaseURL:      cfg.CloudBaseURL,
		CloudAPIKeySet:    cfg.CloudAPIKey != "",
		CloudAPIKeyMasked: aiprovider.MaskSecret(cfg.CloudAPIKey),
		CloudModel:        cfg.CloudModel,
		CloudVoice:        cfg.CloudVoice,
		CloudMaleVoice:    cfg.CloudMaleVoice,
		CloudFemaleVoice:  cfg.CloudFemaleVoice,
		CloudLanguage:     cfg.CloudLanguage,
		CloudFormat:       cfg.CloudFormat,
		LocalMaleSID:      cfg.LocalMaleSID,
		LocalFemaleSID:    cfg.LocalFemaleSID,
		DefaultVoice:      cfg.DefaultVoice,
		DefaultRate:       cfg.DefaultRate,
		LocalPlugin:       localStatus,
		LocalVoices:       CuratedLocalTTSVoices(),
		SystemSupported:   sysSupported,
	}
}

// resolveLocalSpeakerID converts a voice selector ("male", "female", "kokoro:10", "58") into a Kokoro SID.
func resolveLocalSpeakerID(rawVoice string, cfg TTSConfig) int {
	v := strings.TrimSpace(rawVoice)
	if v == "" || strings.EqualFold(v, "auto") {
		v = cfg.DefaultVoice
	}
	lower := strings.ToLower(v)
	if strings.HasPrefix(lower, "kokoro:") {
		if sid, err := strconv.Atoi(strings.TrimSpace(v[len("kokoro:"):])); err == nil && sid >= 0 {
			return sid
		}
	}
	if sid, err := strconv.Atoi(v); err == nil && sid >= 0 {
		return sid
	}
	switch lower {
	case "female", "f", "woman", "xiaoxiao", "huihui", "yaoyao", "serena", "alloy", "nova", "shimmer":
		return cfg.LocalFemaleSID
	case "male", "m", "man", "yunxi", "kangkang", "ethan", "echo", "onyx":
		return cfg.LocalMaleSID
	default:
		if strings.EqualFold(cfg.DefaultVoice, "male") {
			return cfg.LocalMaleSID
		}
		return cfg.LocalFemaleSID
	}
}
