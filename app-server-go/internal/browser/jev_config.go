package browser

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/modelgateway"
	"astrorder.dev/app-server/internal/store"
)

const JevConfigPreference = "services:jev"

// ErrJevUnconfigured indicates no System One / Jev decision model credentials
// are configured (distinct from a configured endpoint failing at runtime).
var ErrJevUnconfigured = errors.New("请配置独立决策模型 API Key")

type jevUnconfiguredError struct {
	msg string
}

func (e jevUnconfiguredError) Error() string { return e.msg }
func (e jevUnconfiguredError) Unwrap() error { return ErrJevUnconfigured }

type JevConfig struct {
	Mode        string `json:"mode"`
	Model       string `json:"model"`
	CustomURL   string `json:"custom_url,omitempty"`
	CustomModel string `json:"custom_model,omitempty"`
}

// ValidateStandaloneURL verifies a user-provided standalone System One endpoint URL.
// Empty string is valid and resolves to DefaultJevURL.
func ValidateStandaloneURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return "", errors.New("独立决策模型接口 URL 无效，请填写 http:// 或 https:// 开头的完整地址")
	}
	return parsed.String(), nil
}

func (c JevConfig) Validate() error {
	if c.Mode != "official" && c.Mode != "gateway" {
		return errors.New("请选择通过 LLM 网关或独立决策模型")
	}
	if c.Mode == "gateway" && strings.TrimSpace(c.Model) == "" {
		return errors.New("请选择 System One 模型")
	}
	if _, err := ValidateStandaloneURL(c.CustomURL); err != nil {
		return err
	}
	return nil
}

func GetJevConfig(ctx context.Context, st *store.Store) (JevConfig, error) {
	config := JevConfig{Mode: "official"}
	if st == nil {
		return config, nil
	}
	pref, err := st.GetPreference(ctx, JevConfigPreference)
	if err != nil || !pref.Exists {
		return config, err
	}
	raw, err := json.Marshal(pref.Value)
	if err != nil {
		return config, err
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		return config, err
	}
	return config, config.Validate()
}

type JevEndpoint struct {
	URL    string `json:"url"`
	APIKey string `json:"api_key"`
	Model  string `json:"model"`
}

func ResolveJevConfig(ctx context.Context, st *store.Store, config JevConfig, officialKey *string) (JevEndpoint, error) {
	if err := config.Validate(); err != nil {
		return JevEndpoint{}, err
	}
	if config.Mode == "official" {
		endpointURL, err := ValidateStandaloneURL(config.CustomURL)
		if err != nil {
			return JevEndpoint{}, err
		}
		isCustomPrivate := endpointURL != "" && aiprovider.IsPrivateEndpoint(endpointURL)
		if endpointURL == "" {
			endpointURL = DefaultJevURL
		}
		model := strings.TrimSpace(config.CustomModel)
		if model == "" {
			model = DefaultJevModel
		}
		key := GetJevKey(ctx, st)
		if officialKey != nil {
			key = strings.TrimSpace(*officialKey)
		}
		if key == "" && !isCustomPrivate {
			return JevEndpoint{}, ErrJevUnconfigured
		}
		return JevEndpoint{URL: endpointURL, APIKey: key, Model: model}, nil
	}
	if st == nil {
		return JevEndpoint{}, errors.New("LLM 网关配置不可用")
	}
	gateway, err := modelgateway.GetGatewayConfig(ctx, st)
	if err != nil {
		return JevEndpoint{}, err
	}
	if gateway.APIKey == "" {
		return JevEndpoint{}, jevUnconfiguredError{msg: "请先在 LLM 网关中保存网关密钥"}
	}
	base, err := url.Parse(strings.TrimRight(gateway.InferenceURL, "/"))
	if err != nil || (base.Scheme != "https" && base.Scheme != "http") || base.Host == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return JevEndpoint{}, errors.New("LLM 网关推理地址无效")
	}
	base.Path = strings.TrimRight(base.Path, "/") + "/systemone"
	return JevEndpoint{URL: base.String(), APIKey: gateway.APIKey, Model: strings.TrimSpace(config.Model)}, nil
}
