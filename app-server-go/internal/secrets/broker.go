package secrets

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultProxyTimeout   = 45 * time.Second
	maxProxyResponseBytes = 4 << 20  // 4 MiB
	maxGatewayBodyBytes   = 16 << 20 // 16 MiB
	defaultGatewayTTL     = 15 * time.Minute
	maxGatewayTTL         = 60 * time.Minute
)

var placeholderPattern = regexp.MustCompile(`\{\{\s*secret:([a-zA-Z0-9_.-]+)\s*\}\}`)

type cachedToken struct {
	AccessToken string
	ExpiresAt   time.Time
}

type gatewayGrant struct {
	Token           string
	SecretID        string
	SecretName      string
	Alias           string
	BotID           string
	BotName         string
	SessionKey      string
	UpstreamBaseURL string
	AuthMode        string
	ExpiresAt       time.Time
}

// Service owns the Secret Vault, platform-agnostic zero-exposure HTTP/Gateway/Token Broker, and HTTP API.
type Service struct {
	vault   *Vault
	options Options
	client  *http.Client

	mu         sync.Mutex
	tokenCache map[string]cachedToken
	grants     map[string]*gatewayGrant
}

// NewService constructs a Secrets Vault & Broker Service.
func NewService(options Options) *Service {
	vaultDir := ""
	if strings.TrimSpace(options.DataDir) != "" {
		vaultDir = filepath.Join(options.DataDir, "secrets-vault")
	}
	client := options.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultProxyTimeout}
	}
	return &Service{
		vault:      NewVault(vaultDir),
		options:    options,
		client:     client,
		tokenCache: make(map[string]cachedToken),
		grants:     make(map[string]*gatewayGrant),
	}
}

// Vault exposes the underlying encrypted vault.
func (s *Service) Vault() *Vault { return s.vault }

// CollectSensitiveValues returns unsealed sensitive field values strictly for local redaction.
func (s *Service) CollectSensitiveValues() map[string]string {
	if s == nil || s.vault == nil {
		return nil
	}
	return s.vault.CollectSensitiveValues()
}

// SetPluginProviderBridge attaches live enabled-plugin provider lookup & custom SDK test hooks.
func (s *Service) SetPluginProviderBridge(lookup ProviderLookup, tester PluginSecretTester) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.options.ProviderLookup = lookup
	s.options.PluginSecretTester = tester
}

// ListEnabledProviders returns secret providers contributed by currently enabled plugins.
func (s *Service) ListEnabledProviders(ctx context.Context) []ProviderSpec {
	s.mu.Lock()
	lookup := s.options.ProviderLookup
	s.mu.Unlock()
	if lookup == nil {
		return []ProviderSpec{}
	}
	items := lookup(ctx)
	if items == nil {
		return []ProviderSpec{}
	}
	return items
}

func (s *Service) findEnabledProvider(ctx context.Context, providerID string) *ProviderSpec {
	pid := strings.TrimSpace(providerID)
	if pid == "" {
		return nil
	}
	for _, p := range s.ListEnabledProviders(ctx) {
		if p.ID == pid {
			cp := p
			return &cp
		}
	}
	return nil
}

// InvalidateSecretCache immediately revokes all cached tokens and ephemeral gateway grants for secretID.
func (s *Service) InvalidateSecretCache(secretID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.tokenCache, secretID)
	for tok, g := range s.grants {
		if g.SecretID == secretID {
			delete(s.grants, tok)
		}
	}
}

// ListViews returns all secrets enriched with live Specialist Bot bindings.
func (s *Service) ListViews(ctx context.Context) ([]SecretView, error) {
	records, err := s.vault.List()
	if err != nil {
		return nil, err
	}
	bindingsBySecret := s.loadBindingsBySecret(ctx)
	out := make([]SecretView, 0, len(records))
	for _, rec := range records {
		bound := bindingsBySecret[rec.ID]
		if bound == nil {
			bound = []BoundBotRef{}
		}
		out = append(out, SecretView{
			SecretRecord: rec,
			BoundBots:    bound,
		})
	}
	return out, nil
}

// GetView returns one secret enriched with live Bot bindings.
func (s *Service) GetView(ctx context.Context, idOrSlug string) (*SecretView, error) {
	rec, err := s.vault.Get(idOrSlug)
	if err != nil {
		return nil, err
	}
	bindingsBySecret := s.loadBindingsBySecret(ctx)
	bound := bindingsBySecret[rec.ID]
	if bound == nil {
		bound = []BoundBotRef{}
	}
	return &SecretView{
		SecretRecord: *rec,
		BoundBots:    bound,
	}, nil
}

func (s *Service) loadBindingsBySecret(ctx context.Context) map[string][]BoundBotRef {
	res := map[string][]BoundBotRef{}
	if s.options.BotLookup == nil {
		return res
	}
	bots, err := s.options.BotLookup(ctx)
	if err != nil {
		return res
	}
	for _, b := range bots {
		for _, bind := range b.SecretBindings {
			if strings.TrimSpace(bind.SecretID) == "" {
				continue
			}
			res[bind.SecretID] = append(res[bind.SecretID], BoundBotRef{
				BotID:        b.ID,
				BotName:      b.Name,
				BotSlug:      b.Slug,
				Alias:        bind.Alias,
				AllowEnvExec: bind.AllowEnvExec,
			})
		}
	}
	return res
}

type resolvedAuth struct {
	bot       BotRef
	binding   BotBinding
	record    SecretRecord
	allValues map[string]string
	sensitive map[string]string
}

func (s *Service) findCallerBots(ctx context.Context, caller CallerContext) ([]BotRef, error) {
	if s.options.BotLookup == nil {
		return nil, nil
	}
	allBots, err := s.options.BotLookup(ctx)
	if err != nil {
		return nil, err
	}
	wsKeys := []string{}
	if k := normalizeWorkspaceKey(caller.Workspace); k != "" {
		wsKeys = append(wsKeys, k)
	}
	if k := normalizeWorkspaceKey(caller.WorktreeRoot); k != "" && (len(wsKeys) == 0 || wsKeys[0] != k) {
		wsKeys = append(wsKeys, k)
	}
	if len(wsKeys) == 0 {
		return nil, nil
	}
	callerConn := normalizeConn(caller.ConnectionID)
	var matched []BotRef
	for _, b := range allBots {
		if normalizeConn(b.ConnectionID) != callerConn {
			continue
		}
		botWS := normalizeWorkspaceKey(b.Workspace)
		if botWS == "" {
			continue
		}
		for _, k := range wsKeys {
			if k == botWS || strings.HasPrefix(k, botWS+"/") {
				matched = append(matched, b)
				break
			}
		}
	}
	return matched, nil
}

func (s *Service) resolveCallerBinding(ctx context.Context, caller CallerContext, alias string, action string) (*resolvedAuth, error) {
	aliasClean := strings.TrimSpace(alias)
	matchedBots, err := s.findCallerBots(ctx, caller)
	if err != nil {
		return nil, err
	}
	if len(matchedBots) == 0 {
		s.vault.RecordAudit(AuditRecord{
			Alias:      aliasClean,
			Action:     action,
			SessionKey: caller.SessionKey(),
			Allowed:    false,
			Status:     "denied",
			Detail:     "当前会话工作区未关联任何已配置密钥的专才 Bot",
		})
		return nil, fmt.Errorf("%w: 当前会话工作区未授权任何密钥，请先在专才 Bot 的「配置与协作 → 密钥引用」中绑定密钥", ErrForbidden)
	}

	var matchedBot *BotRef
	var matchedBinding *BotBinding
	for i := range matchedBots {
		b := &matchedBots[i]
		for j := range b.SecretBindings {
			bind := &b.SecretBindings[j]
			if aliasClean == "" && len(b.SecretBindings) == 1 {
				matchedBot = b
				matchedBinding = bind
				break
			}
			if strings.EqualFold(bind.Alias, aliasClean) || bind.SecretID == aliasClean {
				matchedBot = b
				matchedBinding = bind
				break
			}
		}
		if matchedBinding != nil {
			break
		}
	}

	if matchedBinding == nil {
		s.vault.RecordAudit(AuditRecord{
			Alias:      aliasClean,
			Action:     action,
			BotID:      matchedBots[0].ID,
			BotName:    matchedBots[0].Name,
			SessionKey: caller.SessionKey(),
			Allowed:    false,
			Status:     "denied",
			Detail:     fmt.Sprintf("专才 Bot 未授权引用别名 %q", aliasClean),
		})
		return nil, fmt.Errorf("%w: 当前专才 Bot 未授权密钥别名 %q", ErrForbidden, aliasClean)
	}

	rec, allVals, sensVals, err := s.vault.ResolveValues(matchedBinding.SecretID)
	if err != nil {
		s.vault.RecordAudit(AuditRecord{
			SecretID:   matchedBinding.SecretID,
			Alias:      matchedBinding.Alias,
			Action:     action,
			BotID:      matchedBot.ID,
			BotName:    matchedBot.Name,
			SessionKey: caller.SessionKey(),
			Allowed:    false,
			Status:     "error",
			Detail:     "引用的密钥不存在或无法解密",
		})
		return nil, fmt.Errorf("%w: 引用的密钥不存在或已被删除", ErrNotFound)
	}
	if !rec.Enabled {
		s.vault.RecordAudit(AuditRecord{
			SecretID:   rec.ID,
			SecretName: rec.Name,
			Alias:      matchedBinding.Alias,
			Action:     action,
			BotID:      matchedBot.ID,
			BotName:    matchedBot.Name,
			SessionKey: caller.SessionKey(),
			Allowed:    false,
			Status:     "denied",
			Detail:     "密钥已被停用",
		})
		return nil, fmt.Errorf("%w: 密钥「%s」当前已被停用", ErrForbidden, rec.Name)
	}

	return &resolvedAuth{
		bot:       *matchedBot,
		binding:   *matchedBinding,
		record:    *rec,
		allValues: allVals,
		sensitive: sensVals,
	}, nil
}

// ListAuthorizedForCaller returns metadata and safe usage details for all secrets authorized to the caller's Bot.
// Never returns any sensitive field values.
func (s *Service) ListAuthorizedForCaller(ctx context.Context, caller CallerContext) ([]AuthorizedSecretSummary, error) {
	matchedBots, err := s.findCallerBots(ctx, caller)
	if err != nil {
		return nil, err
	}
	out := make([]AuthorizedSecretSummary, 0)
	seen := map[string]bool{}
	for _, b := range matchedBots {
		for _, bind := range b.SecretBindings {
			if seen[bind.Alias] {
				continue
			}
			rec, err := s.vault.Get(bind.SecretID)
			if err != nil || !rec.Enabled {
				continue
			}
			seen[bind.Alias] = true
			fields := make([]AuthorizedFieldView, 0, len(rec.Fields))
			for _, f := range rec.Fields {
				envName := resolveEnvVarName(bind, f)
				fields = append(fields, AuthorizedFieldView{
					Key:         f.Key,
					Label:       f.Label,
					Sensitive:   f.Sensitive,
					EnvName:     envName,
					PublicValue: f.PublicValue,
					Placeholder: fmt.Sprintf("{{secret:%s}}", f.Key),
				})
			}
			level := "L1_zero_exposure"
			if bind.AllowEnvExec {
				level = "L2_env_exec_enabled"
			}
			out = append(out, AuthorizedSecretSummary{
				Alias:               bind.Alias,
				Name:                rec.Name,
				Description:         rec.Description,
				AllowedHosts:        append([]string(nil), rec.AllowedHosts...),
				SupportsTokenBroker: rec.TokenExchange != nil && strings.TrimSpace(rec.TokenExchange.URL) != "",
				AllowEnvExec:        bind.AllowEnvExec,
				SecurityLevel:       level,
				Fields:              fields,
			})
		}
	}
	return out, nil
}

// ExchangeToken executes the secret's generic declarative TokenExchange rule to obtain a short-lived token.
func (s *Service) ExchangeToken(ctx context.Context, caller CallerContext, req TokenRequest) (*TokenResponse, error) {
	resolved, err := s.resolveCallerBinding(ctx, caller, req.Alias, "token")
	if err != nil {
		return nil, err
	}
	tok, cached, expiresIn, err := s.fetchShortLivedToken(ctx, resolved.record, resolved.binding.Alias, resolved.allValues, resolved.sensitive, req.ForceRefresh)
	if err != nil {
		s.vault.RecordAudit(AuditRecord{
			SecretID:   resolved.record.ID,
			SecretName: resolved.record.Name,
			Alias:      resolved.binding.Alias,
			Action:     "token",
			BotID:      resolved.bot.ID,
			BotName:    resolved.bot.Name,
			SessionKey: caller.SessionKey(),
			Target:     safeTokenTarget(resolved.record.TokenExchange),
			Allowed:    true,
			Status:     "error",
			Detail:     err.Error(),
		})
		return nil, err
	}
	s.vault.TouchLastUsed(resolved.record.ID)
	s.vault.RecordAudit(AuditRecord{
		SecretID:   resolved.record.ID,
		SecretName: resolved.record.Name,
		Alias:      resolved.binding.Alias,
		Action:     "token",
		BotID:      resolved.bot.ID,
		BotName:    resolved.bot.Name,
		SessionKey: caller.SessionKey(),
		Target:     safeTokenTarget(resolved.record.TokenExchange),
		Allowed:    true,
		Status:     "ok",
		Detail:     fmt.Sprintf("cached=%v expires_in=%ds", cached, expiresIn),
	})
	return &TokenResponse{
		OK:          true,
		Alias:       resolved.binding.Alias,
		AccessToken: tok.AccessToken,
		ExpiresIn:   expiresIn,
		ExpiresAt:   tok.ExpiresAt.UTC().Format(time.RFC3339),
		Cached:      cached,
		PublicMeta:  buildPublicMeta(resolved.record),
	}, nil
}

func (s *Service) fetchShortLivedToken(ctx context.Context, rec SecretRecord, alias string, allVals map[string]string, sensVals map[string]string, forceRefresh bool) (cachedToken, bool, int, error) {
	if rec.TokenExchange == nil || strings.TrimSpace(rec.TokenExchange.URL) == "" {
		return cachedToken{}, false, 0, fmt.Errorf("%w: 密钥「%s」未配置短期令牌换取规则，请直接使用 secrets http / gateway-url 占位符代理或在密钥编辑页配置令牌换取规则", ErrInvalid, rec.Name)
	}
	if !forceRefresh {
		s.mu.Lock()
		if cached, ok := s.tokenCache[rec.ID]; ok && time.Now().Add(2*time.Minute).Before(cached.ExpiresAt) {
			s.mu.Unlock()
			rem := int(time.Until(cached.ExpiresAt).Seconds())
			if rem < 0 {
				rem = 0
			}
			return cached, true, rem, nil
		}
		s.mu.Unlock()
	}

	cfg := rec.TokenExchange
	rawURL := replacePlaceholders(cfg.URL, alias, allVals)
	parsedURL, err := validateOutboundURL(rawURL, rec.AllowedHosts, s.options.AllowLoopbackUpstream)
	if err != nil {
		return cachedToken{}, false, 0, err
	}

	method := strings.ToUpper(strings.TrimSpace(cfg.Method))
	if method == "" {
		method = http.MethodPost
	}
	bodyStr := replacePlaceholders(cfg.BodyTemplate, alias, allVals)
	var bodyReader io.Reader
	if bodyStr != "" && method != http.MethodGet {
		bodyReader = strings.NewReader(bodyStr)
	}

	httpReq, err := http.NewRequestWithContext(ctx, method, parsedURL.String(), bodyReader)
	if err != nil {
		return cachedToken{}, false, 0, err
	}
	if strings.ToLower(cfg.ContentType) == "form" {
		httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else if bodyStr != "" {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	httpReq.Header.Set("Accept", "application/json")
	for k, v := range cfg.Headers {
		if strings.EqualFold(k, "Host") {
			continue
		}
		httpReq.Header.Set(k, replacePlaceholders(v, alias, allVals))
	}

	scrubber := NewLabeledScrubber(sensVals)
	httpClient := s.scopedRedirectClient(rec.AllowedHosts)
	resp, err := httpClient.Do(httpReq)
	if err != nil {
		cleanErr, _ := scrubber.ScrubString(err.Error())
		return cachedToken{}, false, 0, fmt.Errorf("请求令牌换取接口失败: %s", cleanErr)
	}
	defer resp.Body.Close()
	rawBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	var decoded any
	if err := json.Unmarshal(rawBody, &decoded); err != nil {
		cleanSnippet, _ := scrubber.ScrubString(truncateString(string(rawBody), 240))
		return cachedToken{}, false, 0, fmt.Errorf("令牌接口返回非 JSON（HTTP %d）: %s", resp.StatusCode, cleanSnippet)
	}

	tokenPath := strings.TrimSpace(cfg.TokenPath)
	if tokenPath == "" {
		tokenPath = "access_token"
	}
	tokenVal := strings.TrimSpace(extractJSONString(decoded, tokenPath))
	if tokenVal == "" {
		cleanSnippet, _ := scrubber.ScrubString(truncateString(string(rawBody), 300))
		return cachedToken{}, false, 0, fmt.Errorf("响应中未提取到令牌字段 %q（HTTP %d）：%s", tokenPath, resp.StatusCode, cleanSnippet)
	}

	expiresPath := strings.TrimSpace(cfg.ExpiresInPath)
	if expiresPath == "" {
		expiresPath = "expires_in"
	}
	expiresIn := extractJSONInt(decoded, expiresPath)
	if expiresIn <= 0 {
		expiresIn = 3600
	}

	entry := cachedToken{
		AccessToken: tokenVal,
		ExpiresAt:   time.Now().Add(time.Duration(expiresIn) * time.Second),
	}
	s.mu.Lock()
	s.tokenCache[rec.ID] = entry
	s.mu.Unlock()
	return entry, false, expiresIn, nil
}

func applyInjectedToken(cfg *TokenExchangeConfig, token string, q url.Values, headers http.Header) {
	injectIn := InjectInHeaderBearer
	injectName := ""
	if cfg != nil {
		if strings.TrimSpace(cfg.InjectIn) != "" {
			injectIn = strings.ToLower(strings.TrimSpace(cfg.InjectIn))
		}
		injectName = strings.TrimSpace(cfg.InjectName)
	}
	switch injectIn {
	case InjectInQuery:
		if injectName == "" {
			injectName = "access_token"
		}
		if q.Get(injectName) == "" || strings.Contains(q.Get(injectName), "{{secret:") {
			q.Set(injectName, token)
		}
	case InjectInHeader:
		if injectName == "" {
			injectName = "Authorization"
		}
		if headers.Get(injectName) == "" {
			headers.Set(injectName, token)
		}
	default:
		if headers.Get("Authorization") == "" {
			headers.Set("Authorization", "Bearer "+token)
		}
	}
}

// ProxyHTTP executes a platform-agnostic zero-exposure outbound HTTP request with placeholder substitution,
// optional automatic bearer/token injection, multipart upload, and response redaction.
func (s *Service) ProxyHTTP(ctx context.Context, caller CallerContext, req HTTPProxyRequest) (*HTTPProxyResponse, error) {
	resolved, err := s.resolveCallerBinding(ctx, caller, req.Alias, "http")
	if err != nil {
		return nil, err
	}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead:
	default:
		return nil, fmt.Errorf("%w: 不支持的 HTTP 方法 %q", ErrInvalid, method)
	}

	rawURL := replacePlaceholders(strings.TrimSpace(req.URL), resolved.binding.Alias, resolved.allValues)
	parsedURL, err := validateOutboundURL(rawURL, resolved.record.AllowedHosts, s.options.AllowLoopbackUpstream)
	if err != nil {
		s.vault.RecordAudit(AuditRecord{
			SecretID:   resolved.record.ID,
			SecretName: resolved.record.Name,
			Alias:      resolved.binding.Alias,
			Action:     "http",
			BotID:      resolved.bot.ID,
			BotName:    resolved.bot.Name,
			SessionKey: caller.SessionKey(),
			Target:     safeURLTarget(req.URL),
			Allowed:    false,
			Status:     "denied",
			Detail:     err.Error(),
		})
		return nil, err
	}

	q := parsedURL.Query()
	for k, v := range req.Query {
		q.Set(k, replacePlaceholders(v, resolved.binding.Alias, resolved.allValues))
	}

	scrubFields := make(map[string]string, len(resolved.sensitive)+1)
	for k, v := range resolved.sensitive {
		scrubFields[resolved.binding.Alias+"."+k] = v
	}

	extraHeaders := make(http.Header)
	for k, v := range req.Headers {
		if strings.EqualFold(k, "Host") {
			continue
		}
		extraHeaders.Set(k, replacePlaceholders(v, resolved.binding.Alias, resolved.allValues))
	}

	authMode := normalizeAuthMode(req.AuthMode)
	switch authMode {
	case AuthModeToken:
		tok, _, _, tokErr := s.fetchShortLivedToken(ctx, resolved.record, resolved.binding.Alias, resolved.allValues, resolved.sensitive, false)
		if tokErr != nil {
			return nil, tokErr
		}
		applyInjectedToken(resolved.record.TokenExchange, tok.AccessToken, q, extraHeaders)
		scrubFields[resolved.binding.Alias+".exchanged_token"] = tok.AccessToken
	case AuthModeBearer:
		if tokenVal := firstSensitiveOrNamed(resolved.record, resolved.allValues); tokenVal != "" {
			if extraHeaders.Get("Authorization") == "" {
				extraHeaders.Set("Authorization", "Bearer "+tokenVal)
			}
		} else if resolved.record.TokenExchange != nil {
			tok, _, _, tokErr := s.fetchShortLivedToken(ctx, resolved.record, resolved.binding.Alias, resolved.allValues, resolved.sensitive, false)
			if tokErr != nil {
				return nil, tokErr
			}
			if extraHeaders.Get("Authorization") == "" {
				extraHeaders.Set("Authorization", "Bearer "+tok.AccessToken)
			}
			scrubFields[resolved.binding.Alias+".exchanged_token"] = tok.AccessToken
		} else {
			return nil, fmt.Errorf("%w: 该密钥未找到可用于 Bearer 认证的字段", ErrInvalid)
		}
	}
	parsedURL.RawQuery = q.Encode()

	var bodyReader io.Reader
	contentTypeOverride := ""
	if len(req.MultipartFiles) > 0 || len(req.MultipartFields) > 0 {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		for k, v := range req.MultipartFields {
			if err := mw.WriteField(k, replacePlaceholders(v, resolved.binding.Alias, resolved.allValues)); err != nil {
				return nil, fmt.Errorf("write multipart field %s: %w", k, err)
			}
		}
		for _, fp := range req.MultipartFiles {
			field := strings.TrimSpace(fp.Field)
			if field == "" {
				field = "file"
			}
			filename := strings.TrimSpace(fp.Filename)
			if filename == "" {
				filename = "upload.bin"
			}
			fileBytes, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(fp.ContentBase64))
			if decErr != nil {
				return nil, fmt.Errorf("%w: multipart 文件 %s base64 解码失败", ErrInvalid, filename)
			}
			if int64(len(fileBytes)) > maxGatewayBodyBytes {
				return nil, fmt.Errorf("%w: 上传文件超过 16 MiB 限制", ErrInvalid)
			}
			var part io.Writer
			if ct := strings.TrimSpace(fp.ContentType); ct != "" {
				h := make(textproto.MIMEHeader)
				h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, escapeQuotes(field), escapeQuotes(filename)))
				h.Set("Content-Type", ct)
				part, err = mw.CreatePart(h)
			} else {
				part, err = mw.CreateFormFile(field, filename)
			}
			if err != nil {
				return nil, err
			}
			if _, err := part.Write(fileBytes); err != nil {
				return nil, err
			}
		}
		if err := mw.Close(); err != nil {
			return nil, err
		}
		bodyReader = &buf
		contentTypeOverride = mw.FormDataContentType()
	} else if strings.TrimSpace(req.BodyBase64) != "" {
		rawBytes, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(req.BodyBase64))
		if decErr != nil {
			return nil, fmt.Errorf("%w: body_base64 解码失败", ErrInvalid)
		}
		bodyReader = bytes.NewReader(rawBytes)
	} else if req.Body != "" {
		substituted := replacePlaceholders(req.Body, resolved.binding.Alias, resolved.allValues)
		bodyReader = strings.NewReader(substituted)
	}

	timeout := defaultProxyTimeout
	if req.TimeoutSeconds > 0 && req.TimeoutSeconds <= 180 {
		timeout = time.Duration(req.TimeoutSeconds) * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	outReq, err := http.NewRequestWithContext(reqCtx, method, parsedURL.String(), bodyReader)
	if err != nil {
		return nil, err
	}
	for k, vals := range extraHeaders {
		for _, v := range vals {
			outReq.Header.Add(k, v)
		}
	}
	if contentTypeOverride != "" {
		outReq.Header.Set("Content-Type", contentTypeOverride)
	}

	httpClient := s.scopedRedirectClient(resolved.record.AllowedHosts)
	resp, err := httpClient.Do(outReq)
	scrubber := NewLabeledScrubber(scrubFields)
	if err != nil {
		cleanErr, _ := scrubber.ScrubString(err.Error())
		s.vault.RecordAudit(AuditRecord{
			SecretID:   resolved.record.ID,
			SecretName: resolved.record.Name,
			Alias:      resolved.binding.Alias,
			Action:     "http",
			BotID:      resolved.bot.ID,
			BotName:    resolved.bot.Name,
			SessionKey: caller.SessionKey(),
			Target:     method + " " + parsedURL.Host + parsedURL.Path,
			Allowed:    true,
			Status:     "error",
			Detail:     cleanErr,
		})
		return nil, fmt.Errorf("代理请求上游失败: %s", cleanErr)
	}
	defer resp.Body.Close()

	limited, err := io.ReadAll(io.LimitReader(resp.Body, maxProxyResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取上游响应失败: %w", err)
	}
	truncated := len(limited) > maxProxyResponseBytes
	if truncated {
		limited = limited[:maxProxyResponseBytes]
	}
	scrubbedBody, redacted := scrubber.ScrubString(string(limited))

	respHeaders := make(map[string]string)
	for _, k := range []string{"Content-Type", "X-Request-Id", "Retry-After", "Location"} {
		if val := resp.Header.Get(k); val != "" {
			cleanVal, wasRedacted := scrubber.ScrubString(val)
			if wasRedacted {
				redacted = true
			}
			respHeaders[k] = cleanVal
		}
	}

	s.vault.TouchLastUsed(resolved.record.ID)
	s.vault.RecordAudit(AuditRecord{
		SecretID:   resolved.record.ID,
		SecretName: resolved.record.Name,
		Alias:      resolved.binding.Alias,
		Action:     "http",
		BotID:      resolved.bot.ID,
		BotName:    resolved.bot.Name,
		SessionKey: caller.SessionKey(),
		Target:     method + " " + parsedURL.Host + parsedURL.Path,
		Allowed:    true,
		Status:     "ok",
		Detail:     fmt.Sprintf("HTTP %d", resp.StatusCode),
	})

	return &HTTPProxyResponse{
		OK:          resp.StatusCode >= 200 && resp.StatusCode < 400,
		StatusCode:  resp.StatusCode,
		Headers:     respHeaders,
		Body:        scrubbedBody,
		Truncated:   truncated,
		Redacted:    redacted,
		UpstreamURL: parsedURL.Scheme + "://" + parsedURL.Host + parsedURL.Path,
	}, nil
}

// IssueGatewayURL mints an ephemeral local reverse proxy base URL bound strictly to an allowlisted upstream host.
func (s *Service) IssueGatewayURL(ctx context.Context, caller CallerContext, req GatewayRequest) (*GatewayResponse, error) {
	resolved, err := s.resolveCallerBinding(ctx, caller, req.Alias, "gateway_issue")
	if err != nil {
		return nil, err
	}
	upstream := strings.TrimSpace(req.UpstreamBaseURL)
	if upstream == "" {
		if baseURL := strings.TrimSpace(resolved.allValues["base_url"]); baseURL != "" {
			upstream = baseURL
		} else if len(resolved.record.AllowedHosts) > 0 {
			h := resolved.record.AllowedHosts[0]
			if !strings.HasPrefix(h, "*.") {
				upstream = "https://" + h
			}
		}
	}
	parsedUpstream, err := validateOutboundURL(upstream, resolved.record.AllowedHosts, s.options.AllowLoopbackUpstream)
	if err != nil {
		s.vault.RecordAudit(AuditRecord{
			SecretID:   resolved.record.ID,
			SecretName: resolved.record.Name,
			Alias:      resolved.binding.Alias,
			Action:     "gateway_issue",
			BotID:      resolved.bot.ID,
			BotName:    resolved.bot.Name,
			SessionKey: caller.SessionKey(),
			Target:     safeURLTarget(upstream),
			Allowed:    false,
			Status:     "denied",
			Detail:     err.Error(),
		})
		return nil, err
	}
	cleanUpstream := strings.TrimRight(parsedUpstream.Scheme+"://"+parsedUpstream.Host+parsedUpstream.Path, "/")

	authMode := normalizeAuthMode(req.AuthMode)
	if strings.TrimSpace(req.AuthMode) == "" && resolved.record.TokenExchange != nil {
		authMode = AuthModeToken
	}

	ttl := defaultGatewayTTL
	if req.TTLSeconds > 0 {
		ttl = time.Duration(req.TTLSeconds) * time.Second
		if ttl > maxGatewayTTL {
			ttl = maxGatewayTTL
		}
		if ttl < 30*time.Second {
			ttl = 30 * time.Second
		}
	}

	token := randomHex(32)
	expiresAt := time.Now().Add(ttl)
	grant := &gatewayGrant{
		Token:           token,
		SecretID:        resolved.record.ID,
		SecretName:      resolved.record.Name,
		Alias:           resolved.binding.Alias,
		BotID:           resolved.bot.ID,
		BotName:         resolved.bot.Name,
		SessionKey:      caller.SessionKey(),
		UpstreamBaseURL: cleanUpstream,
		AuthMode:        authMode,
		ExpiresAt:       expiresAt,
	}

	s.mu.Lock()
	s.pruneExpiredGrantsLocked()
	s.grants[token] = grant
	s.mu.Unlock()

	gwPath := GatewayPrefix + token
	baseURL := "http://127.0.0.1:30001"
	if s.options.LocalBaseURL != nil {
		if candidate := strings.TrimRight(strings.TrimSpace(s.options.LocalBaseURL()), "/"); candidate != "" {
			baseURL = candidate
		}
	}

	placeholders := make(map[string]string, len(resolved.record.Fields))
	for _, f := range resolved.record.Fields {
		placeholders[f.Key] = fmt.Sprintf("{{secret:%s}}", f.Key)
	}

	s.vault.RecordAudit(AuditRecord{
		SecretID:   resolved.record.ID,
		SecretName: resolved.record.Name,
		Alias:      resolved.binding.Alias,
		Action:     "gateway_issue",
		BotID:      resolved.bot.ID,
		BotName:    resolved.bot.Name,
		SessionKey: caller.SessionKey(),
		Target:     cleanUpstream,
		Allowed:    true,
		Status:     "ok",
		Detail:     fmt.Sprintf("auth=%s ttl=%ds", authMode, int(ttl.Seconds())),
	})

	return &GatewayResponse{
		OK:              true,
		Alias:           resolved.binding.Alias,
		GatewayURL:      baseURL + gwPath,
		GatewayPath:     gwPath,
		UpstreamBaseURL: cleanUpstream,
		AuthMode:        authMode,
		ExpiresAt:       expiresAt.UTC().Format(time.RFC3339),
		Placeholders:    placeholders,
		PublicMeta:      buildPublicMeta(resolved.record),
	}, nil
}

// ServeGatewayHTTP handles SDK / HTTP client traffic sent to /api/v1/secrets/gw/<token>/<upstream-path>.
func (s *Service) ServeGatewayHTTP(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, GatewayPrefix)
	token := rest
	upstreamRelPath := ""
	if idx := strings.IndexByte(rest, '/'); idx >= 0 {
		token = rest[:idx]
		upstreamRelPath = rest[idx:]
	}
	if strings.TrimSpace(token) == "" {
		writeJSONError(w, http.StatusUnauthorized, "missing secret gateway grant token")
		return
	}

	s.mu.Lock()
	grant, ok := s.grants[token]
	if ok && time.Now().After(grant.ExpiresAt) {
		delete(s.grants, token)
		ok = false
	}
	s.mu.Unlock()
	if !ok {
		writeJSONError(w, http.StatusUnauthorized, "secret gateway grant expired or revoked")
		return
	}

	rec, allVals, sensVals, err := s.vault.ResolveValues(grant.SecretID)
	if err != nil || !rec.Enabled {
		writeJSONError(w, http.StatusForbidden, "secret disabled or removed")
		return
	}

	if s.options.BotLookup != nil {
		if bots, bErr := s.options.BotLookup(r.Context()); bErr == nil {
			stillBound := false
			for _, b := range bots {
				if b.ID != grant.BotID {
					continue
				}
				for _, bind := range b.SecretBindings {
					if bind.SecretID == grant.SecretID {
						stillBound = true
						break
					}
				}
			}
			if !stillBound {
				s.InvalidateSecretCache(grant.SecretID)
				writeJSONError(w, http.StatusForbidden, "secret binding has been revoked")
				return
			}
		}
	}

	targetRaw := grant.UpstreamBaseURL + upstreamRelPath
	parsedTarget, err := validateOutboundURL(targetRaw, rec.AllowedHosts, s.options.AllowLoopbackUpstream)
	if err != nil {
		writeJSONError(w, http.StatusForbidden, err.Error())
		return
	}

	q := parsedTarget.Query()
	for k, vals := range r.URL.Query() {
		q.Del(k)
		for _, v := range vals {
			q.Add(k, replacePlaceholders(v, grant.Alias, allVals))
		}
	}

	scrubFields := make(map[string]string, len(sensVals)+1)
	for k, v := range sensVals {
		scrubFields[grant.Alias+"."+k] = v
	}

	outHeaders := make(http.Header)
	for k, vals := range r.Header {
		switch strings.ToLower(k) {
		case "host", "content-length", "connection", "transfer-encoding", "cookie", "x-astrorder-token":
			continue
		}
		for _, v := range vals {
			outHeaders.Add(k, replacePlaceholders(v, grant.Alias, allVals))
		}
	}

	switch grant.AuthMode {
	case AuthModeToken:
		tok, _, _, tokErr := s.fetchShortLivedToken(r.Context(), *rec, grant.Alias, allVals, sensVals, false)
		if tokErr != nil {
			writeJSONError(w, http.StatusBadGateway, tokErr.Error())
			return
		}
		applyInjectedToken(rec.TokenExchange, tok.AccessToken, q, outHeaders)
		scrubFields[grant.Alias+".exchanged_token"] = tok.AccessToken
	case AuthModeBearer:
		if tokenVal := firstSensitiveOrNamed(*rec, allVals); tokenVal != "" {
			if outHeaders.Get("Authorization") == "" {
				outHeaders.Set("Authorization", "Bearer "+tokenVal)
			}
		} else if rec.TokenExchange != nil {
			tok, _, _, tokErr := s.fetchShortLivedToken(r.Context(), *rec, grant.Alias, allVals, sensVals, false)
			if tokErr != nil {
				writeJSONError(w, http.StatusBadGateway, tokErr.Error())
				return
			}
			if outHeaders.Get("Authorization") == "" {
				outHeaders.Set("Authorization", "Bearer "+tok.AccessToken)
			}
			scrubFields[grant.Alias+".exchanged_token"] = tok.AccessToken
		}
	}
	parsedTarget.RawQuery = q.Encode()

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, maxGatewayBodyBytes+1))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "failed to read request body")
		return
	}
	if int64(len(rawBody)) > maxGatewayBodyBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "request body exceeds 16 MiB gateway limit")
		return
	}

	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if len(rawBody) > 0 && (ct == "" || strings.Contains(ct, "json") || strings.Contains(ct, "text/") || strings.Contains(ct, "x-www-form-urlencoded") || strings.Contains(ct, "xml")) {
		rawBody = []byte(replacePlaceholders(string(rawBody), grant.Alias, allVals))
	}

	outReq, err := http.NewRequestWithContext(r.Context(), r.Method, parsedTarget.String(), bytes.NewReader(rawBody))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	outReq.Header = outHeaders

	httpClient := s.scopedRedirectClient(rec.AllowedHosts)
	resp, err := httpClient.Do(outReq)
	scrubber := NewLabeledScrubber(scrubFields)
	if err != nil {
		cleanErr, _ := scrubber.ScrubString(err.Error())
		s.vault.RecordAudit(AuditRecord{
			SecretID:   rec.ID,
			SecretName: rec.Name,
			Alias:      grant.Alias,
			Action:     "gateway_proxy",
			BotID:      grant.BotID,
			BotName:    grant.BotName,
			SessionKey: grant.SessionKey,
			Target:     r.Method + " " + parsedTarget.Host + parsedTarget.Path,
			Allowed:    true,
			Status:     "error",
			Detail:     cleanErr,
		})
		writeJSONError(w, http.StatusBadGateway, "gateway upstream error: "+cleanErr)
		return
	}
	defer resp.Body.Close()

	respCT := strings.ToLower(resp.Header.Get("Content-Type"))
	for k, vals := range resp.Header {
		switch strings.ToLower(k) {
		case "content-length", "transfer-encoding", "connection", "set-cookie":
			continue
		}
		for _, v := range vals {
			cleanVal, _ := scrubber.ScrubString(v)
			w.Header().Add(k, cleanVal)
		}
	}

	s.vault.TouchLastUsed(rec.ID)
	s.vault.RecordAudit(AuditRecord{
		SecretID:   rec.ID,
		SecretName: rec.Name,
		Alias:      grant.Alias,
		Action:     "gateway_proxy",
		BotID:      grant.BotID,
		BotName:    grant.BotName,
		SessionKey: grant.SessionKey,
		Target:     r.Method + " " + parsedTarget.Host + parsedTarget.Path,
		Allowed:    true,
		Status:     "ok",
		Detail:     fmt.Sprintf("HTTP %d", resp.StatusCode),
	})

	isTextual := respCT == "" || strings.Contains(respCT, "json") || strings.Contains(respCT, "text/") || strings.Contains(respCT, "xml") || strings.Contains(respCT, "javascript")
	if isTextual {
		respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, maxProxyResponseBytes))
		scrubbed, _ := scrubber.ScrubBytes(respBytes)
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(scrubbed)
		return
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, maxGatewayBodyBytes))
}

// IssueExecLease issues a scoped env map + redaction list ONLY if the Bot binding explicitly opted into L2 AllowEnvExec.
func (s *Service) IssueExecLease(ctx context.Context, caller CallerContext, alias string, commandHint string) (*ExecLeaseResponse, error) {
	resolved, err := s.resolveCallerBinding(ctx, caller, alias, "exec_lease")
	if err != nil {
		return nil, err
	}
	if !resolved.binding.AllowEnvExec {
		s.vault.RecordAudit(AuditRecord{
			SecretID:   resolved.record.ID,
			SecretName: resolved.record.Name,
			Alias:      resolved.binding.Alias,
			Action:     "exec_lease",
			BotID:      resolved.bot.ID,
			BotName:    resolved.bot.Name,
			SessionKey: caller.SessionKey(),
			Target:     commandHint,
			Allowed:    false,
			Status:     "denied",
			Detail:     "该密钥绑定仅开启 L1 零明文代理，未允许子进程环境变量注入",
		})
		return nil, fmt.Errorf("%w: 密钥 %q 当前为 L1 零明文安全代理模式（不允许环境变量注入）。请优先使用 `aoa secrets http` / `secrets token` / `secrets gateway-url`；如官方 SDK 确需直接读取环境变量，请到专才 Bot 的「配置与协作 → 密钥引用」中手动开启 L2 子进程注入。", ErrForbidden, resolved.binding.Alias)
	}

	env := make(map[string]string, len(resolved.record.Fields))
	redacts := make([]string, 0, len(resolved.sensitive))
	for _, f := range resolved.record.Fields {
		val := resolved.allValues[f.Key]
		if val == "" {
			continue
		}
		envName := resolveEnvVarName(resolved.binding, f)
		if envName != "" {
			env[envName] = val
		}
		if f.Sensitive {
			redacts = append(redacts, val)
		}
	}

	s.vault.TouchLastUsed(resolved.record.ID)
	s.vault.RecordAudit(AuditRecord{
		SecretID:   resolved.record.ID,
		SecretName: resolved.record.Name,
		Alias:      resolved.binding.Alias,
		Action:     "exec_lease",
		BotID:      resolved.bot.ID,
		BotName:    resolved.bot.Name,
		SessionKey: caller.SessionKey(),
		Target:     commandHint,
		Allowed:    true,
		Status:     "ok",
		Detail:     fmt.Sprintf("injected %d env vars", len(env)),
	})

	return &ExecLeaseResponse{
		OK:           true,
		Alias:        resolved.binding.Alias,
		BotName:      resolved.bot.Name,
		Env:          env,
		RedactValues: redacts,
	}, nil
}

// TestSecret verifies vault decryption integrity, optionally delegates live SDK testing
// to an enabled plugin's test_endpoint, or runs the declarative TokenExchange rule and applies
// any plugin-contributed error_hints.
func (s *Service) TestSecret(ctx context.Context, idOrSlug string) (*TestResult, error) {
	rec, allVals, sensVals, err := s.vault.ResolveValues(idOrSlug)
	if err != nil {
		return nil, err
	}
	res := &TestResult{
		Meta: buildPublicMeta(*rec),
	}

	provider := s.findEnabledProvider(ctx, rec.ProviderID)

	// 1. If the secret's enabled plugin provides a custom backend test_endpoint, delegate to the plugin.
	s.mu.Lock()
	pluginTester := s.options.PluginSecretTester
	s.mu.Unlock()
	if provider != nil && strings.TrimSpace(provider.TestEndpoint) != "" && pluginTester != nil {
		scrubber := NewLabeledScrubber(sensVals)
		pluginResp, pErr := pluginTester(ctx, provider.PluginID, provider.TestEndpoint, map[string]any{
			"secret_id":     rec.ID,
			"provider_id":   provider.ID,
			"allowed_hosts": rec.AllowedHosts,
			"fields":        allVals,
		})
		if pErr != nil {
			cleanErr, _ := scrubber.ScrubString(pErr.Error())
			res.OK = false
			res.Message = cleanErr
			res.Hint = matchProviderErrorHint(provider.ErrorHints, cleanErr)
			s.vault.RecordAudit(AuditRecord{
				SecretID:   rec.ID,
				SecretName: rec.Name,
				Action:     "test",
				Target:     "plugin:" + provider.PluginID + provider.TestEndpoint,
				Allowed:    true,
				Status:     "error",
				Detail:     res.Message,
			})
			return res, nil
		}
		okVal, _ := pluginResp["ok"].(bool)
		msgStr, _ := pluginResp["message"].(string)
		hintStr, _ := pluginResp["hint"].(string)
		msgStr, _ = scrubber.ScrubString(msgStr)
		hintStr, _ = scrubber.ScrubString(hintStr)
		if hintStr == "" && !okVal {
			hintStr = matchProviderErrorHint(provider.ErrorHints, msgStr)
		}
		res.OK = okVal
		res.Message = msgStr
		res.Hint = hintStr
		if exp := extractJSONInt(pluginResp, "expires_in"); exp > 0 {
			res.ExpiresIn = exp
		}
		status := "ok"
		if !res.OK {
			status = "error"
		}
		s.vault.RecordAudit(AuditRecord{
			SecretID:   rec.ID,
			SecretName: rec.Name,
			Action:     "test",
			Target:     "plugin:" + provider.PluginID + provider.TestEndpoint,
			Allowed:    true,
			Status:     status,
			Detail:     res.Message,
		})
		return res, nil
	}

	// 2. Otherwise, if a declarative TokenExchange rule is configured, test live token exchange.
	if rec.TokenExchange != nil && strings.TrimSpace(rec.TokenExchange.URL) != "" {
		_, _, expiresIn, tokErr := s.fetchShortLivedToken(ctx, *rec, rec.Slug, allVals, sensVals, true)
		if tokErr != nil {
			res.OK = false
			res.Message = tokErr.Error()
			if provider != nil {
				res.Hint = matchProviderErrorHint(provider.ErrorHints, tokErr.Error())
			}
			s.vault.RecordAudit(AuditRecord{
				SecretID:   rec.ID,
				SecretName: rec.Name,
				Action:     "test",
				Target:     safeTokenTarget(rec.TokenExchange),
				Allowed:    true,
				Status:     "error",
				Detail:     res.Message,
			})
			return res, nil
		}
		res.OK = true
		res.ExpiresIn = expiresIn
		res.Message = fmt.Sprintf("短期令牌换取测试通过（有效时长约 %d 秒），加密存储与白名单配置正常。", expiresIn)
		s.vault.RecordAudit(AuditRecord{
			SecretID:   rec.ID,
			SecretName: rec.Name,
			Action:     "test",
			Target:     safeTokenTarget(rec.TokenExchange),
			Allowed:    true,
			Status:     "ok",
			Detail:     fmt.Sprintf("expires_in=%ds", expiresIn),
		})
		return res, nil
	}

	missing := []string{}
	for _, f := range rec.Fields {
		if !f.HasValue {
			missing = append(missing, f.Key)
		}
	}
	if len(missing) > 0 {
		res.OK = false
		res.Message = fmt.Sprintf("以下字段尚未填写值：%s", strings.Join(missing, "、"))
		return res, nil
	}
	if len(rec.AllowedHosts) == 0 {
		res.OK = true
		res.Message = fmt.Sprintf("本机加密/解密校验通过（%d 个字段已就绪）。", len(rec.Fields))
		res.Hint = "提示：当前未配置域名白名单，L1 代理与本地网关请求将被拦截，直到补充允许访问的 HTTPS 域名。"
		return res, nil
	}
	res.OK = true
	res.Message = fmt.Sprintf("本机加密/解密校验通过（%d 个字段已就绪，白名单域名：%s）。", len(rec.Fields), strings.Join(rec.AllowedHosts, ", "))
	return res, nil
}

func (s *Service) scopedRedirectClient(allowedHosts []string) *http.Client {
	cp := *s.client
	cp.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("stopped after 5 redirects")
		}
		if _, err := validateOutboundURL(req.URL.String(), allowedHosts, s.options.AllowLoopbackUpstream); err != nil {
			return fmt.Errorf("redirect blocked by secret host allowlist: %w", err)
		}
		return nil
	}
	return &cp
}

func (s *Service) pruneExpiredGrantsLocked() {
	now := time.Now()
	for k, g := range s.grants {
		if now.After(g.ExpiresAt) {
			delete(s.grants, k)
		}
	}
}

// HostAllowed reports whether host matches at least one allowlist rule (exact or *.suffix).
func HostAllowed(host string, allowedHosts []string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if h == "" || len(allowedHosts) == 0 {
		return false
	}
	for _, rule := range allowedHosts {
		r := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(rule), "."))
		if r == "" {
			continue
		}
		if strings.HasPrefix(r, "*.") {
			suffix := r[1:]
			if strings.HasSuffix(h, suffix) && len(h) > len(suffix) {
				return true
			}
		} else if h == r {
			return true
		}
	}
	return false
}

func validateOutboundURL(rawURL string, allowedHosts []string, allowLoopback bool) (*url.URL, error) {
	if strings.TrimSpace(rawURL) == "" {
		return nil, fmt.Errorf("%w: 目标 URL 不能为空", ErrInvalid)
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("%w: 无效 URL: %v", ErrInvalid, err)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%w: 禁止在 URL 中嵌入 userinfo 凭证", ErrForbidden)
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return nil, fmt.Errorf("%w: URL 缺少主机名", ErrInvalid)
	}
	isLoop := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if scheme != "https" {
		if !(allowLoopback && scheme == "http" && isLoop) {
			return nil, fmt.Errorf("%w: 密钥代理仅允许使用 HTTPS 协议访问上游（收到 %q）", ErrForbidden, scheme)
		}
	}
	if !HostAllowed(host, allowedHosts) {
		return nil, fmt.Errorf("%w: 目标域名 %q 不在密钥白名单（%s）中，已拒绝注入以防密钥外泄", ErrForbidden, host, strings.Join(allowedHosts, ", "))
	}
	if ip := net.ParseIP(host); ip != nil {
		if !allowLoopback && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified()) {
			return nil, fmt.Errorf("%w: 禁止密钥代理访问内网或回环地址 %q", ErrForbidden, host)
		}
	}
	return u, nil
}

func replacePlaceholders(input, alias string, values map[string]string) string {
	if input == "" || !strings.Contains(input, "{{") {
		return input
	}
	return placeholderPattern.ReplaceAllStringFunc(input, func(match string) string {
		sub := placeholderPattern.FindStringSubmatch(match)
		if len(sub) < 2 {
			return match
		}
		ref := strings.TrimSpace(sub[1])
		key := ref
		if dot := strings.IndexByte(ref, '.'); dot > 0 {
			prefix := ref[:dot]
			if strings.EqualFold(prefix, alias) {
				key = ref[dot+1:]
			}
		}
		if val, ok := values[strings.ToLower(key)]; ok {
			return val
		}
		if val, ok := values[key]; ok {
			return val
		}
		return match
	})
}

func extractJSONPath(root any, path string) any {
	cur := root
	for _, seg := range strings.Split(strings.TrimSpace(path), ".") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur, ok = m[seg]
		if !ok {
			return nil
		}
	}
	return cur
}

func extractJSONString(root any, path string) string {
	val := extractJSONPath(root, path)
	if s, ok := val.(string); ok {
		return s
	}
	return ""
}

func extractJSONInt(root any, path string) int {
	val := extractJSONPath(root, path)
	switch n := val.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i)
		}
	case string:
		if i, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
			return i
		}
	}
	return 0
}

func normalizeAuthMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case AuthModeToken:
		return AuthModeToken
	case AuthModeBearer:
		return AuthModeBearer
	default:
		return AuthModeNone
	}
}

func resolveEnvVarName(bind BotBinding, f SecretFieldMeta) string {
	if bind.EnvMap != nil {
		if mapped := normalizeEnvName(bind.EnvMap[f.Key]); mapped != "" {
			return mapped
		}
	}
	if f.EnvName != "" {
		return f.EnvName
	}
	return normalizeEnvName(bind.Alias + "_" + f.Key)
}

func buildPublicMeta(rec SecretRecord) map[string]string {
	meta := make(map[string]string)
	for _, f := range rec.Fields {
		if !f.Sensitive && f.PublicValue != "" {
			meta[f.Key] = f.PublicValue
		}
	}
	if len(meta) == 0 {
		return nil
	}
	return meta
}

func firstSensitiveOrNamed(rec SecretRecord, values map[string]string) string {
	for _, k := range []string{"api_key", "token", "access_token", "secret_key", "secret"} {
		if v := strings.TrimSpace(values[k]); v != "" {
			return v
		}
	}
	for _, f := range rec.Fields {
		if f.Sensitive {
			if v := strings.TrimSpace(values[f.Key]); v != "" {
				return v
			}
		}
	}
	return ""
}

func matchProviderErrorHint(hints []ProviderErrorHint, message string) string {
	if len(hints) == 0 || strings.TrimSpace(message) == "" {
		return ""
	}
	for _, h := range hints {
		pattern := strings.TrimSpace(h.Match)
		if pattern == "" || strings.TrimSpace(h.Hint) == "" {
			continue
		}
		if re, err := regexp.Compile(pattern); err == nil {
			if sub := re.FindStringSubmatchIndex(message); sub != nil {
				expanded := re.ExpandString(nil, h.Hint, message, sub)
				return string(expanded)
			}
			continue
		}
		if strings.Contains(message, pattern) {
			return h.Hint
		}
	}
	return ""
}

func safeURLTarget(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "(invalid-url)"
	}
	return u.Host + u.Path
}

func safeTokenTarget(cfg *TokenExchangeConfig) string {
	if cfg == nil {
		return ""
	}
	return safeURLTarget(cfg.URL)
}

func truncateString(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

func escapeQuotes(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
}

func normalizeWorkspaceKey(ws string) string {
	clean := strings.TrimSpace(ws)
	if clean == "" {
		return ""
	}
	clean = strings.ReplaceAll(clean, "\\", "/")
	clean = strings.TrimRight(clean, "/")
	if len(clean) >= 2 && clean[1] == ':' {
		clean = strings.ToLower(clean[:1]) + clean[1:]
	}
	return clean
}

func normalizeConn(conn string) string {
	c := strings.TrimSpace(conn)
	if c == "" || strings.EqualFold(c, "local") {
		return "local"
	}
	return c
}
