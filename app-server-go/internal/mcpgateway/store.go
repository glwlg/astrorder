package mcpgateway

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrNotFound = errors.New("mcp gateway service not found")
	ErrInvalid  = errors.New("invalid mcp gateway input")
	ErrConflict = errors.New("mcp gateway slug already exists")
)

var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,47}$`)

const (
	maxVaultBytes  = 512 << 10
	maxCallLogs    = 200
	tokenByteCount = 24
)

type indexDocument struct {
	Version  int             `json:"version"`
	Settings GatewaySettings `json:"settings"`
	Services []ServiceRecord `json:"services"`
}

// vaultStore manages non-secret index.json, OS-sealed per-service vault files, and capped logs.jsonl.
type vaultStore struct {
	dir      string
	mu       sync.Mutex
	loaded   bool
	settings GatewaySettings
	services []ServiceRecord
	logs     []CallLogEntry
	logsOk   bool
}

func newVaultStore(dir string) *vaultStore {
	return &vaultStore{dir: strings.TrimSpace(dir)}
}

func randomHex(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func newID(prefix string) string {
	h, err := randomHex(8)
	if err != nil {
		return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
	}
	return prefix + "_" + h
}

func newGatewayToken() (string, error) {
	h, err := randomHex(tokenByteCount)
	if err != nil {
		return "", err
	}
	return "ao_mcp_" + h, nil
}

// MaskSecret masks sensitive tokens/keys for safe display in UI and logs.
func MaskSecret(val string) string {
	r := []rune(strings.TrimSpace(val))
	n := len(r)
	if n == 0 {
		return ""
	}
	if n <= 6 {
		return "••••"
	}
	if n <= 12 {
		return string(r[:2]) + "••••" + string(r[n-2:])
	}
	return string(r[:4]) + "••••••" + string(r[n-4:])
}

func isPlaceholderValue(v string) bool {
	trimmed := strings.TrimSpace(v)
	return trimmed == "" || trimmed == RedactedSentinel || trimmed == "••••" || strings.Contains(trimmed, "••••")
}

func normalizeSlug(raw string) (string, error) {
	clean := strings.ToLower(strings.TrimSpace(raw))
	if !slugPattern.MatchString(clean) {
		return "", fmt.Errorf("%w: 服务标识（slug）仅支持小写字母、数字、点、横线和下划线（1-48 字符）", ErrInvalid)
	}
	return clean, nil
}

func sanitizeSlugFromName(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	for _, r := range lower {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else if r == ' ' || r == '/' || r == ':' {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-_.")
	if out == "" {
		out = "mcp-" + newID("svc")[4:10]
	}
	if len(out) > 48 {
		out = out[:48]
	}
	if !slugPattern.MatchString(out) {
		out = "m" + out
		if len(out) > 48 {
			out = out[:48]
		}
	}
	return out
}

func validateHTTPURL(raw, label string) (string, error) {
	val := strings.TrimSpace(raw)
	if val == "" {
		return "", fmt.Errorf("%w: %s不能为空", ErrInvalid, label)
	}
	u, err := url.Parse(val)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("%w: %s必须是有效的 http:// 或 https:// 地址", ErrInvalid, label)
	}
	return strings.TrimRight(val, "/"), nil
}

func validateOptionalBaseURL(raw string) (string, error) {
	val := strings.TrimSpace(raw)
	if val == "" {
		return "", nil
	}
	return validateHTTPURL(val, "跨机访问基地址")
}

func checkNoSelfLoop(upstreamURL, slug string) error {
	u, err := url.Parse(upstreamURL)
	if err != nil {
		return nil
	}
	cleanPath := strings.TrimRight(u.Path, "/")
	if cleanPath == "/mcp/"+slug || strings.HasPrefix(cleanPath, "/mcp/"+slug+"/") {
		return fmt.Errorf("%w: 上游地址不能指向当前 MCP 网关自身路由 /mcp/%s", ErrInvalid, slug)
	}
	return nil
}

func (v *vaultStore) ensureDirLocked() error {
	if v.dir == "" {
		return errors.New("mcp gateway data directory is not configured")
	}
	if err := os.MkdirAll(v.dir, 0o700); err != nil {
		return fmt.Errorf("create mcp gateway dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(v.dir, "entries"), 0o700); err != nil {
		return fmt.Errorf("create mcp gateway entries dir: %w", err)
	}
	return nil
}

func (v *vaultStore) indexPath() string { return filepath.Join(v.dir, "index.json") }
func (v *vaultStore) entryPath(id string) string {
	return filepath.Join(v.dir, "entries", id+".vault")
}
func (v *vaultStore) logsPath() string { return filepath.Join(v.dir, "logs.jsonl") }

func readPrivateFile(path string, maxBytes int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("vault file %s is not a regular file", filepath.Base(path))
	}
	if maxBytes > 0 && info.Size() > maxBytes {
		return nil, fmt.Errorf("vault file %s exceeds size limit", filepath.Base(path))
	}
	return os.ReadFile(path)
}

func writePrivateFile(dir string, data []byte, commit func(temp string) error) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".mcpgw-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	_ = tmp.Chmod(0o600)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := commit(tmpPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func atomicWriteFile(path string, data []byte) error {
	return writePrivateFile(filepath.Dir(path), data, func(temp string) error {
		return os.Rename(temp, path)
	})
}

func (v *vaultStore) loadLocked() error {
	if v.loaded {
		return nil
	}
	if v.dir == "" {
		v.services = []ServiceRecord{}
		v.loaded = true
		return nil
	}
	raw, err := os.ReadFile(v.indexPath())
	if errors.Is(err, os.ErrNotExist) {
		v.services = []ServiceRecord{}
		v.loaded = true
		return nil
	}
	if err != nil {
		return fmt.Errorf("read mcp gateway index: %w", err)
	}
	var doc indexDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("parse mcp gateway index: %w", err)
	}
	v.settings = doc.Settings
	if doc.Services == nil {
		doc.Services = []ServiceRecord{}
	}
	v.services = doc.Services
	v.loaded = true
	return nil
}

func (v *vaultStore) saveIndexLocked() error {
	if v.dir == "" {
		return nil
	}
	if err := v.ensureDirLocked(); err != nil {
		return err
	}
	doc := indexDocument{
		Version:  1,
		Settings: v.settings,
		Services: v.services,
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(v.indexPath(), raw)
}

func (v *vaultStore) saveVaultLocked(serviceID string, payload ServiceVaultPayload) error {
	if v.dir == "" {
		return nil
	}
	if err := v.ensureDirLocked(); err != nil {
		return err
	}
	plain, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	sealed, err := v.seal(plain, true)
	if err != nil {
		return fmt.Errorf("seal mcp gateway secrets: %w", err)
	}
	return atomicWriteFile(v.entryPath(serviceID), sealed)
}

func (v *vaultStore) loadVaultLocked(serviceID string) (ServiceVaultPayload, error) {
	if v.dir == "" {
		return ServiceVaultPayload{AccountSecrets: map[string]AccountSecrets{}}, nil
	}
	sealed, err := readPrivateFile(v.entryPath(serviceID), maxVaultBytes)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ServiceVaultPayload{AccountSecrets: map[string]AccountSecrets{}}, nil
		}
		return ServiceVaultPayload{}, fmt.Errorf("read mcp gateway vault: %w", err)
	}
	plain, err := v.unseal(sealed)
	if err != nil {
		return ServiceVaultPayload{}, fmt.Errorf("unseal mcp gateway vault: %w", err)
	}
	var payload ServiceVaultPayload
	if err := json.Unmarshal(plain, &payload); err != nil {
		return ServiceVaultPayload{}, fmt.Errorf("parse mcp gateway vault: %w", err)
	}
	if payload.AccountSecrets == nil {
		payload.AccountSecrets = map[string]AccountSecrets{}
	}
	return payload, nil
}

func (v *vaultStore) deleteVaultLocked(serviceID string) {
	if v.dir == "" {
		return
	}
	_ = os.Remove(v.entryPath(serviceID))
}

func buildAccountMeta(in AccountInput, existing *AccountMeta, secrets AccountSecrets, now string) AccountMeta {
	id := strings.TrimSpace(in.ID)
	if id == "" {
		if existing != nil && existing.ID != "" {
			id = existing.ID
		} else {
			id = newID("acc")
		}
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		if existing != nil && existing.Name != "" {
			name = existing.Name
		} else {
			name = "默认账号"
		}
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	} else if existing != nil {
		enabled = existing.Enabled
	}
	headerKeys := make([]string, 0, len(secrets.Headers))
	maskedHeaders := make(map[string]string, len(secrets.Headers))
	for k, val := range secrets.Headers {
		headerKeys = append(headerKeys, k)
		maskedHeaders[k] = MaskSecret(val)
	}
	sort.Strings(headerKeys)

	queryKeys := make([]string, 0, len(secrets.QueryParams))
	maskedQuery := make(map[string]string, len(secrets.QueryParams))
	for k, val := range secrets.QueryParams {
		queryKeys = append(queryKeys, k)
		maskedQuery[k] = MaskSecret(val)
	}
	sort.Strings(queryKeys)

	preview := "无鉴权头"
	if len(headerKeys) > 0 {
		first := headerKeys[0]
		preview = fmt.Sprintf("%s: %s", first, maskedHeaders[first])
		if len(headerKeys) > 1 {
			preview += fmt.Sprintf(" (+%d)", len(headerKeys)-1)
		}
	} else if len(queryKeys) > 0 {
		first := queryKeys[0]
		preview = fmt.Sprintf("?%s=%s", first, maskedQuery[first])
	}

	meta := AccountMeta{
		ID:                  id,
		Name:                name,
		Note:                strings.TrimSpace(in.Note),
		Enabled:             enabled,
		UpstreamURLOverride: strings.TrimRight(strings.TrimSpace(in.UpstreamURLOverride), "/"),
		HeaderKeys:          headerKeys,
		MaskedHeaders:       maskedHeaders,
		QueryParamKeys:      queryKeys,
		MaskedQueryParams:   maskedQuery,
		MaskedPreview:       preview,
		CreatedAt:           now,
		UpdatedAt:           now,
	}
	if existing != nil {
		meta.CreatedAt = existing.CreatedAt
		meta.CallCount = existing.CallCount
		meta.ErrorCount = existing.ErrorCount
		meta.LastStatus = existing.LastStatus
		meta.LastUsedAt = existing.LastUsedAt
		meta.LastError = existing.LastError
	}
	return meta
}

func mergeSecretMap(incoming, existing map[string]string) map[string]string {
	out := map[string]string{}
	for rawK, rawV := range incoming {
		k := strings.TrimSpace(rawK)
		if k == "" {
			continue
		}
		v := strings.TrimSpace(rawV)
		if isPlaceholderValue(v) {
			if prev, ok := existing[k]; ok && prev != "" {
				out[k] = prev
			}
			continue
		}
		out[k] = v
	}
	return out
}

func cleanStaticHeaders(in map[string]string) map[string]string {
	out := map[string]string{}
	for rawK, rawV := range in {
		k := strings.TrimSpace(rawK)
		v := strings.TrimSpace(rawV)
		if k != "" && v != "" {
			out[k] = v
		}
	}
	return out
}

func cloneServiceRecord(rec ServiceRecord) ServiceRecord {
	cp := rec
	cp.StaticHeaders = make(map[string]string, len(rec.StaticHeaders))
	for k, v := range rec.StaticHeaders {
		cp.StaticHeaders[k] = v
	}
	cp.Accounts = make([]AccountMeta, len(rec.Accounts))
	for i, acc := range rec.Accounts {
		accCp := acc
		accCp.HeaderKeys = append([]string(nil), acc.HeaderKeys...)
		accCp.QueryParamKeys = append([]string(nil), acc.QueryParamKeys...)
		accCp.MaskedHeaders = make(map[string]string, len(acc.MaskedHeaders))
		for k, v := range acc.MaskedHeaders {
			accCp.MaskedHeaders[k] = v
		}
		accCp.MaskedQueryParams = make(map[string]string, len(acc.MaskedQueryParams))
		for k, v := range acc.MaskedQueryParams {
			accCp.MaskedQueryParams[k] = v
		}
		cp.Accounts[i] = accCp
	}
	return cp
}

func (v *vaultStore) ListState() (GatewaySettings, []ServiceRecord, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.loadLocked(); err != nil {
		return GatewaySettings{}, nil, err
	}
	out := make([]ServiceRecord, len(v.services))
	for i, s := range v.services {
		out[i] = cloneServiceRecord(s)
	}
	return v.settings, out, nil
}

func (v *vaultStore) UpdateSettings(customBaseURL string) (GatewaySettings, error) {
	clean, err := validateOptionalBaseURL(customBaseURL)
	if err != nil {
		return GatewaySettings{}, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.loadLocked(); err != nil {
		return GatewaySettings{}, err
	}
	v.settings.CustomBaseURL = clean
	if err := v.saveIndexLocked(); err != nil {
		return GatewaySettings{}, err
	}
	return v.settings, nil
}

func (v *vaultStore) CreateService(req CreateServiceRequest) (ServiceRecord, error) {
	slug, err := normalizeSlug(req.Slug)
	if err != nil {
		return ServiceRecord{}, err
	}
	upstreamURL, err := validateHTTPURL(req.UpstreamURL, "上游 MCP 地址")
	if err != nil {
		return ServiceRecord{}, err
	}
	if err := checkNoSelfLoop(upstreamURL, slug); err != nil {
		return ServiceRecord{}, err
	}
	displayName := strings.TrimSpace(req.DisplayName)
	if displayName == "" {
		displayName = slug
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.loadLocked(); err != nil {
		return ServiceRecord{}, err
	}
	for _, existing := range v.services {
		if existing.Slug == slug {
			return ServiceRecord{}, fmt.Errorf("%w: 网关路由 /mcp/%s 已存在", ErrConflict, slug)
		}
	}

	token, err := newGatewayToken()
	if err != nil {
		return ServiceRecord{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	serviceID := newID("mcpgw")

	accountsIn := req.Accounts
	if len(accountsIn) == 0 {
		accountsIn = []AccountInput{{Name: "默认账号"}}
	}
	accountMetas := make([]AccountMeta, 0, len(accountsIn))
	secretMap := make(map[string]AccountSecrets, len(accountsIn))
	for _, accIn := range accountsIn {
		if strings.TrimSpace(accIn.UpstreamURLOverride) != "" {
			if _, uErr := validateHTTPURL(accIn.UpstreamURLOverride, "账号覆盖上游地址"); uErr != nil {
				return ServiceRecord{}, uErr
			}
			if loopErr := checkNoSelfLoop(accIn.UpstreamURLOverride, slug); loopErr != nil {
				return ServiceRecord{}, loopErr
			}
		}
		sec := AccountSecrets{
			Headers:     mergeSecretMap(accIn.Headers, nil),
			QueryParams: mergeSecretMap(accIn.QueryParams, nil),
		}
		meta := buildAccountMeta(accIn, nil, sec, now)
		accountMetas = append(accountMetas, meta)
		secretMap[meta.ID] = sec
	}

	activeIdx := req.ActiveIndex
	if activeIdx < 0 || activeIdx >= len(accountMetas) {
		activeIdx = 0
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	requireAuth := true
	if req.RequireAuth != nil {
		requireAuth = *req.RequireAuth
	}
	autoFailover := false
	if req.AutoFailover != nil {
		autoFailover = *req.AutoFailover
	}

	rec := ServiceRecord{
		ID:                 serviceID,
		Slug:               slug,
		DisplayName:        displayName,
		Description:        strings.TrimSpace(req.Description),
		UpstreamURL:        upstreamURL,
		Enabled:            enabled,
		RequireAuth:        requireAuth,
		AutoFailover:       autoFailover,
		StaticHeaders:      cleanStaticHeaders(req.StaticHeaders),
		ActiveAccountID:    accountMetas[activeIdx].ID,
		Accounts:           accountMetas,
		GatewayTokenMasked: MaskSecret(token),
		CreatedAt:          now,
		UpdatedAt:          now,
	}

	if err := v.saveVaultLocked(serviceID, ServiceVaultPayload{
		GatewayToken:   token,
		AccountSecrets: secretMap,
	}); err != nil {
		return ServiceRecord{}, err
	}
	v.services = append(v.services, rec)
	if err := v.saveIndexLocked(); err != nil {
		v.services = v.services[:len(v.services)-1]
		v.deleteVaultLocked(serviceID)
		return ServiceRecord{}, err
	}
	return cloneServiceRecord(rec), nil
}

func (v *vaultStore) UpdateService(id string, req UpdateServiceRequest) (ServiceRecord, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.loadLocked(); err != nil {
		return ServiceRecord{}, err
	}
	idx := -1
	for i := range v.services {
		if v.services[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return ServiceRecord{}, ErrNotFound
	}
	cur := cloneServiceRecord(v.services[idx])
	vaultPayload, err := v.loadVaultLocked(id)
	if err != nil {
		return ServiceRecord{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)

	if req.Slug != nil {
		nextSlug, err := normalizeSlug(*req.Slug)
		if err != nil {
			return ServiceRecord{}, err
		}
		for i, other := range v.services {
			if i != idx && other.Slug == nextSlug {
				return ServiceRecord{}, fmt.Errorf("%w: 网关路由 /mcp/%s 已存在", ErrConflict, nextSlug)
			}
		}
		cur.Slug = nextSlug
	}
	if req.DisplayName != nil {
		name := strings.TrimSpace(*req.DisplayName)
		if name != "" {
			cur.DisplayName = name
		}
	}
	if req.Description != nil {
		cur.Description = strings.TrimSpace(*req.Description)
	}
	if req.UpstreamURL != nil {
		u, err := validateHTTPURL(*req.UpstreamURL, "上游 MCP 地址")
		if err != nil {
			return ServiceRecord{}, err
		}
		cur.UpstreamURL = u
	}
	if err := checkNoSelfLoop(cur.UpstreamURL, cur.Slug); err != nil {
		return ServiceRecord{}, err
	}
	if req.Enabled != nil {
		cur.Enabled = *req.Enabled
	}
	if req.RequireAuth != nil {
		cur.RequireAuth = *req.RequireAuth
	}
	if req.AutoFailover != nil {
		cur.AutoFailover = *req.AutoFailover
	}
	if req.StaticHeaders != nil {
		cur.StaticHeaders = cleanStaticHeaders(req.StaticHeaders)
	}

	if req.Accounts != nil {
		if len(req.Accounts) == 0 {
			return ServiceRecord{}, fmt.Errorf("%w: 至少保留一个账号配置", ErrInvalid)
		}
		existingByID := make(map[string]*AccountMeta, len(cur.Accounts))
		for i := range cur.Accounts {
			acc := cur.Accounts[i]
			existingByID[acc.ID] = &acc
		}
		nextMetas := make([]AccountMeta, 0, len(req.Accounts))
		nextSecrets := make(map[string]AccountSecrets, len(req.Accounts))
		for _, accIn := range req.Accounts {
			if strings.TrimSpace(accIn.UpstreamURLOverride) != "" {
				if _, uErr := validateHTTPURL(accIn.UpstreamURLOverride, "账号覆盖上游地址"); uErr != nil {
					return ServiceRecord{}, uErr
				}
				if loopErr := checkNoSelfLoop(accIn.UpstreamURLOverride, cur.Slug); loopErr != nil {
					return ServiceRecord{}, loopErr
				}
			}
			var existingMeta *AccountMeta
			var prevSec AccountSecrets
			if accIn.ID != "" {
				existingMeta = existingByID[accIn.ID]
				prevSec = vaultPayload.AccountSecrets[accIn.ID]
			}
			sec := AccountSecrets{
				Headers:     mergeSecretMap(accIn.Headers, prevSec.Headers),
				QueryParams: mergeSecretMap(accIn.QueryParams, prevSec.QueryParams),
			}
			meta := buildAccountMeta(accIn, existingMeta, sec, now)
			nextMetas = append(nextMetas, meta)
			nextSecrets[meta.ID] = sec
		}
		cur.Accounts = nextMetas
		vaultPayload.AccountSecrets = nextSecrets
	}

	if req.ActiveAccountID != nil {
		targetAcc := strings.TrimSpace(*req.ActiveAccountID)
		found := false
		for _, acc := range cur.Accounts {
			if acc.ID == targetAcc {
				found = true
				break
			}
		}
		if !found {
			return ServiceRecord{}, fmt.Errorf("%w: 指定的账号不存在", ErrInvalid)
		}
		cur.ActiveAccountID = targetAcc
	} else {
		// Ensure active account still exists
		found := false
		for _, acc := range cur.Accounts {
			if acc.ID == cur.ActiveAccountID {
				found = true
				break
			}
		}
		if !found && len(cur.Accounts) > 0 {
			cur.ActiveAccountID = cur.Accounts[0].ID
		}
	}

	cur.UpdatedAt = now
	if err := v.saveVaultLocked(id, vaultPayload); err != nil {
		return ServiceRecord{}, err
	}
	v.services[idx] = cur
	if err := v.saveIndexLocked(); err != nil {
		return ServiceRecord{}, err
	}
	return cloneServiceRecord(cur), nil
}

func (v *vaultStore) AppendAccount(serviceID string, accIn AccountInput, makeActive bool) (ServiceRecord, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.loadLocked(); err != nil {
		return ServiceRecord{}, err
	}
	idx := -1
	for i := range v.services {
		if v.services[i].ID == serviceID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return ServiceRecord{}, ErrNotFound
	}
	cur := cloneServiceRecord(v.services[idx])
	vaultPayload, err := v.loadVaultLocked(serviceID)
	if err != nil {
		return ServiceRecord{}, err
	}
	if strings.TrimSpace(accIn.UpstreamURLOverride) != "" {
		if _, uErr := validateHTTPURL(accIn.UpstreamURLOverride, "账号覆盖上游地址"); uErr != nil {
			return ServiceRecord{}, uErr
		}
		if loopErr := checkNoSelfLoop(accIn.UpstreamURLOverride, cur.Slug); loopErr != nil {
			return ServiceRecord{}, loopErr
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	sec := AccountSecrets{
		Headers:     mergeSecretMap(accIn.Headers, nil),
		QueryParams: mergeSecretMap(accIn.QueryParams, nil),
	}
	meta := buildAccountMeta(accIn, nil, sec, now)
	cur.Accounts = append(cur.Accounts, meta)
	vaultPayload.AccountSecrets[meta.ID] = sec
	if makeActive || cur.ActiveAccountID == "" {
		cur.ActiveAccountID = meta.ID
	}
	cur.UpdatedAt = now
	if err := v.saveVaultLocked(serviceID, vaultPayload); err != nil {
		return ServiceRecord{}, err
	}
	v.services[idx] = cur
	if err := v.saveIndexLocked(); err != nil {
		return ServiceRecord{}, err
	}
	return cloneServiceRecord(cur), nil
}

func (v *vaultStore) SwitchAccount(serviceID, accountID string) (ServiceRecord, error) {
	return v.UpdateService(serviceID, UpdateServiceRequest{ActiveAccountID: &accountID})
}

func (v *vaultStore) RotateToken(serviceID string) (ServiceRecord, string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.loadLocked(); err != nil {
		return ServiceRecord{}, "", err
	}
	idx := -1
	for i := range v.services {
		if v.services[i].ID == serviceID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return ServiceRecord{}, "", ErrNotFound
	}
	payload, err := v.loadVaultLocked(serviceID)
	if err != nil {
		return ServiceRecord{}, "", err
	}
	nextToken, err := newGatewayToken()
	if err != nil {
		return ServiceRecord{}, "", err
	}
	payload.GatewayToken = nextToken
	if err := v.saveVaultLocked(serviceID, payload); err != nil {
		return ServiceRecord{}, "", err
	}
	v.services[idx].GatewayTokenMasked = MaskSecret(nextToken)
	v.services[idx].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := v.saveIndexLocked(); err != nil {
		return ServiceRecord{}, "", err
	}
	return cloneServiceRecord(v.services[idx]), nextToken, nil
}

func (v *vaultStore) DeleteService(serviceID string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.loadLocked(); err != nil {
		return err
	}
	idx := -1
	for i := range v.services {
		if v.services[i].ID == serviceID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return ErrNotFound
	}
	v.services = append(v.services[:idx], v.services[idx+1:]...)
	v.deleteVaultLocked(serviceID)
	return v.saveIndexLocked()
}

// UpsertPluginManagedService creates or reconciles a plugin-managed gateway route without ever
// clobbering a user-created route or rotating the existing gateway bearer token.
func (v *vaultStore) UpsertPluginManagedService(spec PluginManagedMCP) (ServiceRecord, ServiceVaultPayload, bool, error) {
	pluginID := strings.TrimSpace(spec.PluginID)
	if pluginID == "" {
		return ServiceRecord{}, ServiceVaultPayload{}, false, fmt.Errorf("%w: plugin_id is required", ErrInvalid)
	}
	slug, err := normalizeSlug(spec.Slug)
	if err != nil {
		return ServiceRecord{}, ServiceVaultPayload{}, false, err
	}
	upstreamURL, err := validateHTTPURL(spec.UpstreamURL, "上游 MCP 地址")
	if err != nil {
		return ServiceRecord{}, ServiceVaultPayload{}, false, err
	}
	if err := checkNoSelfLoop(upstreamURL, slug); err != nil {
		return ServiceRecord{}, ServiceVaultPayload{}, false, err
	}
	displayName := strings.TrimSpace(spec.DisplayName)
	if displayName == "" {
		displayName = slug
	}
	description := strings.TrimSpace(spec.Description)
	staticHeaders := cleanStaticHeaders(spec.StaticHeaders)
	secretHeaders := cleanStaticHeaders(spec.Headers)
	pluginLabel := strings.TrimSpace(spec.PluginName)
	if pluginLabel == "" {
		pluginLabel = pluginID
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.loadLocked(); err != nil {
		return ServiceRecord{}, ServiceVaultPayload{}, false, err
	}

	idx := -1
	for i := range v.services {
		if v.services[i].Slug == slug {
			idx = i
			break
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)

	if idx >= 0 {
		existing := v.services[idx]
		if existing.ManagedByPlugin == "" {
			return ServiceRecord{}, ServiceVaultPayload{}, false, fmt.Errorf("%w: 网关路由 /mcp/%s 已由用户手工配置，插件 %q 跳过托管", ErrConflict, slug, pluginID)
		}
		if existing.ManagedByPlugin != pluginID {
			return ServiceRecord{}, ServiceVaultPayload{}, false, fmt.Errorf("%w: 网关路由 /mcp/%s 已被插件 %q 托管", ErrConflict, slug, existing.ManagedByPlugin)
		}

		payload, err := v.loadVaultLocked(existing.ID)
		if err != nil {
			return ServiceRecord{}, ServiceVaultPayload{}, false, err
		}
		if payload.GatewayToken == "" {
			tok, tokErr := newGatewayToken()
			if tokErr != nil {
				return ServiceRecord{}, ServiceVaultPayload{}, false, tokErr
			}
			payload.GatewayToken = tok
		}
		if payload.AccountSecrets == nil {
			payload.AccountSecrets = map[string]AccountSecrets{}
		}

		var prevMeta *AccountMeta
		activeID := existing.ActiveAccountID
		for i := range existing.Accounts {
			if existing.Accounts[i].ID == activeID || (activeID == "" && i == 0) {
				cp := existing.Accounts[i]
				prevMeta = &cp
				activeID = cp.ID
				break
			}
		}
		prevHeaders := payload.AccountSecrets[activeID].Headers
		if existing.DisplayName == displayName &&
			existing.Description == description &&
			existing.UpstreamURL == upstreamURL &&
			existing.Enabled &&
			existing.RequireAuth == spec.RequireAuth &&
			stringMapEqual(existing.StaticHeaders, staticHeaders) &&
			stringMapEqual(prevHeaders, secretHeaders) &&
			existing.GatewayTokenMasked == MaskSecret(payload.GatewayToken) &&
			prevMeta != nil {
			return cloneServiceRecord(existing), payload, false, nil
		}

		cur := cloneServiceRecord(existing)
		cur.DisplayName = displayName
		cur.Description = description
		cur.UpstreamURL = upstreamURL
		cur.Enabled = true
		cur.RequireAuth = spec.RequireAuth
		cur.StaticHeaders = staticHeaders
		cur.GatewayTokenMasked = MaskSecret(payload.GatewayToken)
		cur.UpdatedAt = now

		accSec := AccountSecrets{Headers: secretHeaders}
		accIn := AccountInput{
			ID:   activeID,
			Name: "插件托管",
			Note: "由插件 " + pluginLabel + " 自动维护",
		}
		meta := buildAccountMeta(accIn, prevMeta, accSec, now)
		cur.ActiveAccountID = meta.ID
		if prevMeta == nil || len(cur.Accounts) == 0 {
			cur.Accounts = []AccountMeta{meta}
		} else {
			replaced := false
			for i := range cur.Accounts {
				if cur.Accounts[i].ID == meta.ID {
					cur.Accounts[i] = meta
					replaced = true
					break
				}
			}
			if !replaced {
				cur.Accounts = append([]AccountMeta{meta}, cur.Accounts...)
			}
		}
		payload.AccountSecrets[meta.ID] = accSec

		if err := v.saveVaultLocked(cur.ID, payload); err != nil {
			return ServiceRecord{}, ServiceVaultPayload{}, false, err
		}
		v.services[idx] = cur
		if err := v.saveIndexLocked(); err != nil {
			return ServiceRecord{}, ServiceVaultPayload{}, false, err
		}
		return cloneServiceRecord(cur), payload, true, nil
	}

	token, err := newGatewayToken()
	if err != nil {
		return ServiceRecord{}, ServiceVaultPayload{}, false, err
	}
	serviceID := newID("mcpgw")
	accSec := AccountSecrets{Headers: secretHeaders}
	accMeta := buildAccountMeta(AccountInput{
		Name: "插件托管",
		Note: "由插件 " + pluginLabel + " 自动维护",
	}, nil, accSec, now)

	rec := ServiceRecord{
		ID:                 serviceID,
		Slug:               slug,
		DisplayName:        displayName,
		Description:        description,
		ManagedByPlugin:    pluginID,
		UpstreamURL:        upstreamURL,
		Enabled:            true,
		RequireAuth:        spec.RequireAuth,
		AutoFailover:       false,
		StaticHeaders:      staticHeaders,
		ActiveAccountID:    accMeta.ID,
		Accounts:           []AccountMeta{accMeta},
		GatewayTokenMasked: MaskSecret(token),
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	payload := ServiceVaultPayload{
		GatewayToken: token,
		AccountSecrets: map[string]AccountSecrets{
			accMeta.ID: accSec,
		},
	}

	if err := v.saveVaultLocked(serviceID, payload); err != nil {
		return ServiceRecord{}, ServiceVaultPayload{}, false, err
	}
	v.services = append(v.services, rec)
	if err := v.saveIndexLocked(); err != nil {
		v.services = v.services[:len(v.services)-1]
		v.deleteVaultLocked(serviceID)
		return ServiceRecord{}, ServiceVaultPayload{}, false, err
	}
	return cloneServiceRecord(rec), payload, true, nil
}

// PrunePluginManagedServices removes all plugin-managed gateway routes whose (slug, plugin_id)
// pair is no longer present in activeBySlug. User-managed routes (ManagedByPlugin == "") are never touched.
func (v *vaultStore) PrunePluginManagedServices(activeBySlug map[string]string) ([]ServiceRecord, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.loadLocked(); err != nil {
		return nil, err
	}
	kept := make([]ServiceRecord, 0, len(v.services))
	removed := []ServiceRecord{}
	for _, rec := range v.services {
		if rec.ManagedByPlugin == "" {
			kept = append(kept, rec)
			continue
		}
		if owner, ok := activeBySlug[rec.Slug]; ok && owner == rec.ManagedByPlugin {
			kept = append(kept, rec)
			continue
		}
		removed = append(removed, cloneServiceRecord(rec))
		v.deleteVaultLocked(rec.ID)
	}
	if len(removed) == 0 {
		return nil, nil
	}
	v.services = kept
	if err := v.saveIndexLocked(); err != nil {
		return nil, err
	}
	return removed, nil
}

func stringMapEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		if vb, ok := b[k]; !ok || va != vb {
			return false
		}
	}
	return true
}

func (v *vaultStore) GetServiceWithSecretsByID(serviceID string) (ServiceRecord, ServiceVaultPayload, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.loadLocked(); err != nil {
		return ServiceRecord{}, ServiceVaultPayload{}, err
	}
	for _, s := range v.services {
		if s.ID == serviceID {
			payload, err := v.loadVaultLocked(s.ID)
			if err != nil {
				return ServiceRecord{}, ServiceVaultPayload{}, err
			}
			return cloneServiceRecord(s), payload, nil
		}
	}
	return ServiceRecord{}, ServiceVaultPayload{}, ErrNotFound
}

func (v *vaultStore) GetServiceWithSecretsBySlug(slug string) (ServiceRecord, ServiceVaultPayload, error) {
	clean := strings.ToLower(strings.TrimSpace(slug))
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.loadLocked(); err != nil {
		return ServiceRecord{}, ServiceVaultPayload{}, err
	}
	for _, s := range v.services {
		if s.Slug == clean {
			payload, err := v.loadVaultLocked(s.ID)
			if err != nil {
				return ServiceRecord{}, ServiceVaultPayload{}, err
			}
			return cloneServiceRecord(s), payload, nil
		}
	}
	return ServiceRecord{}, ServiceVaultPayload{}, ErrNotFound
}

func (v *vaultStore) RecordCallStats(serviceID, accountID, promotedAccountID string, statusCode int, latencyMS int64, errSummary string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.loadLocked(); err != nil {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for i := range v.services {
		if v.services[i].ID != serviceID {
			continue
		}
		v.services[i].TotalCalls++
		if statusCode == 0 || statusCode >= 400 {
			v.services[i].TotalErrors++
		}
		v.services[i].LastCallAt = now
		v.services[i].LastStatus = statusCode
		v.services[i].LastLatencyMS = latencyMS
		if promotedAccountID != "" {
			v.services[i].ActiveAccountID = promotedAccountID
			v.services[i].UpdatedAt = now
		}
		for j := range v.services[i].Accounts {
			if v.services[i].Accounts[j].ID == accountID {
				v.services[i].Accounts[j].CallCount++
				if statusCode == 0 || statusCode >= 400 {
					v.services[i].Accounts[j].ErrorCount++
					v.services[i].Accounts[j].LastError = errSummary
				} else {
					v.services[i].Accounts[j].LastError = ""
				}
				v.services[i].Accounts[j].LastStatus = statusCode
				v.services[i].Accounts[j].LastUsedAt = now
				break
			}
		}
		_ = v.saveIndexLocked()
		return
	}
}

func (v *vaultStore) loadLogsLocked() {
	if v.logsOk {
		return
	}
	v.logs = []CallLogEntry{}
	v.logsOk = true
	if v.dir == "" {
		return
	}
	f, err := os.Open(v.logsPath())
	if err != nil {
		return
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 16*1024), 256*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var item CallLogEntry
		if json.Unmarshal([]byte(line), &item) == nil {
			v.logs = append(v.logs, item)
		}
	}
	if len(v.logs) > maxCallLogs {
		v.logs = append([]CallLogEntry(nil), v.logs[len(v.logs)-maxCallLogs:]...)
	}
}

func (v *vaultStore) AppendLog(entry CallLogEntry) {
	if entry.ID == "" {
		entry.ID = newID("log")
	}
	if entry.Timestamp == "" {
		entry.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.loadLogsLocked()
	v.logs = append(v.logs, entry)
	if len(v.logs) > maxCallLogs {
		v.logs = append([]CallLogEntry(nil), v.logs[len(v.logs)-maxCallLogs:]...)
	}
	v.persistLogsLocked()
}

func (v *vaultStore) persistLogsLocked() {
	if v.dir == "" {
		return
	}
	if err := v.ensureDirLocked(); err != nil {
		return
	}
	var b strings.Builder
	for _, item := range v.logs {
		raw, err := json.Marshal(item)
		if err != nil {
			continue
		}
		b.Write(raw)
		b.WriteByte('\n')
	}
	_ = atomicWriteFile(v.logsPath(), []byte(b.String()))
}

func (v *vaultStore) ListLogs(limit int, serviceID string) []CallLogEntry {
	if limit <= 0 || limit > maxCallLogs {
		limit = 60
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.loadLogsLocked()
	out := make([]CallLogEntry, 0, min(limit, len(v.logs)))
	for i := len(v.logs) - 1; i >= 0 && len(out) < limit; i-- {
		if serviceID != "" && v.logs[i].ServiceID != serviceID {
			continue
		}
		out = append(out, v.logs[i])
	}
	return out
}

func (v *vaultStore) ClearLogs(serviceID string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.loadLogsLocked()
	if serviceID == "" {
		v.logs = []CallLogEntry{}
	} else {
		kept := make([]CallLogEntry, 0, len(v.logs))
		for _, item := range v.logs {
			if item.ServiceID != serviceID {
				kept = append(kept, item)
			}
		}
		v.logs = kept
	}
	v.persistLogsLocked()
}
