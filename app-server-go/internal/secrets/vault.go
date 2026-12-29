package secrets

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
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

var (
	ErrNotFound  = errors.New("secret not found")
	ErrInvalid   = errors.New("invalid secret input")
	ErrConflict  = errors.New("secret conflict")
	ErrForbidden = errors.New("secret access denied")
)

const (
	maxVaultBytes  = 512 << 10 // 512 KiB per sealed entry
	maxAuditBuffer = 500
)

type indexDocument struct {
	Version int            `json:"version"`
	Items   []SecretRecord `json:"items"`
}

// Vault stores non-secret metadata in index.json and seals sensitive field values
// into per-entry encrypted files using Windows DPAPI or Unix AES-256-GCM.
type Vault struct {
	dir     string
	mu      sync.Mutex
	records []SecretRecord
	loaded  bool
	audit   []AuditRecord
	auditOk bool
}

// NewVault creates a Vault backed by dir (typically <DataDir>/secrets-vault).
func NewVault(dir string) *Vault {
	return &Vault{dir: strings.TrimSpace(dir)}
}

// MaskValue masks a sensitive value safely for UI preview.
func MaskValue(val string) string {
	r := []rune(strings.TrimSpace(val))
	n := len(r)
	if n == 0 {
		return ""
	}
	if n <= 4 {
		return "••••"
	}
	if n <= 10 {
		return string(r[:2]) + "••••" + string(r[n-2:])
	}
	return string(r[:4]) + "••••••" + string(r[n-4:])
}

func (v *Vault) ensureDirLocked() error {
	if v.dir == "" {
		return errors.New("secret vault directory is not configured")
	}
	if err := os.MkdirAll(v.dir, 0o700); err != nil {
		return fmt.Errorf("create secret vault dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(v.dir, "entries"), 0o700); err != nil {
		return fmt.Errorf("create secret entries dir: %w", err)
	}
	return nil
}

func (v *Vault) indexPath() string {
	return filepath.Join(v.dir, "index.json")
}

func (v *Vault) entryPath(id string) string {
	return filepath.Join(v.dir, "entries", id+".vault")
}

func (v *Vault) auditPath() string {
	return filepath.Join(v.dir, "audit.jsonl")
}

func (v *Vault) loadLocked() error {
	if v.loaded {
		return nil
	}
	if v.dir == "" {
		v.records = []SecretRecord{}
		v.loaded = true
		return nil
	}
	raw, err := os.ReadFile(v.indexPath())
	if errors.Is(err, os.ErrNotExist) {
		v.records = []SecretRecord{}
		v.loaded = true
		return nil
	}
	if err != nil {
		return fmt.Errorf("read secret vault index: %w", err)
	}
	var doc indexDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("parse secret vault index: %w", err)
	}
	if doc.Items == nil {
		doc.Items = []SecretRecord{}
	}
	v.records = doc.Items
	v.loaded = true
	return nil
}

func (v *Vault) saveIndexLocked() error {
	if err := v.ensureDirLocked(); err != nil {
		return err
	}
	doc := indexDocument{
		Version: 1,
		Items:   v.records,
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal secret index: %w", err)
	}
	return writeAtomicPrivateFile(v.dir, v.indexPath(), raw)
}

func (v *Vault) readSealedMapLocked(id string) (map[string]string, error) {
	raw, err := readPrivateFile(v.entryPath(id), maxVaultBytes)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read sealed secret %s: %w", id, err)
	}
	plain, err := v.unseal(raw)
	if err != nil {
		return nil, fmt.Errorf("decrypt secret %s: %w", id, err)
	}
	values := map[string]string{}
	if len(plain) > 0 {
		if err := json.Unmarshal(plain, &values); err != nil {
			return nil, fmt.Errorf("decode secret %s: %w", id, err)
		}
	}
	return values, nil
}

func (v *Vault) writeSealedMapLocked(id string, values map[string]string) error {
	if err := v.ensureDirLocked(); err != nil {
		return err
	}
	if len(values) == 0 {
		_ = os.Remove(v.entryPath(id))
		return nil
	}
	plain, err := json.Marshal(values)
	if err != nil {
		return fmt.Errorf("marshal secret payload: %w", err)
	}
	sealed, err := v.seal(plain, true)
	if err != nil {
		return fmt.Errorf("encrypt secret payload: %w", err)
	}
	return writeAtomicPrivateFile(filepath.Join(v.dir, "entries"), v.entryPath(id), sealed)
}

// List returns copies of all secret metadata records (zero plaintext sensitive values).
func (v *Vault) List() ([]SecretRecord, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.loadLocked(); err != nil {
		return nil, err
	}
	out := make([]SecretRecord, len(v.records))
	for i, r := range v.records {
		out[i] = cloneRecord(r)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	return out, nil
}

// Get returns a copy of one secret metadata record by ID or slug.
func (v *Vault) Get(idOrSlug string) (*SecretRecord, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.loadLocked(); err != nil {
		return nil, err
	}
	idx := v.findIndexLocked(idOrSlug)
	if idx < 0 {
		return nil, ErrNotFound
	}
	cp := cloneRecord(v.records[idx])
	return &cp, nil
}

// Create seals sensitive fields and saves a new secret entry.
func (v *Vault) Create(req CreateSecretRequest) (*SecretRecord, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: 密钥名称不能为空", ErrInvalid)
	}
	if len(req.Fields) == 0 {
		return nil, fmt.Errorf("%w: 至少需要配置一个密钥字段", ErrInvalid)
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.loadLocked(); err != nil {
		return nil, err
	}

	slug := normalizeSlug(req.Slug)
	if slug == "" {
		slug = normalizeSlug(name)
	}
	if slug == "" {
		slug = "secret-" + randomHex(3)
	}
	slug = ensureUniqueSlug(slug, "", v.records)

	tokCfg, err := normalizeTokenExchange(req.TokenExchange)
	if err != nil {
		return nil, err
	}

	hosts := normalizeAllowedHosts(req.AllowedHosts)
	if len(hosts) == 0 && tokCfg != nil {
		if h := hostFromRaw(tokCfg.URL); h != "" {
			hosts = append(hosts, h)
		}
	}
	if len(hosts) == 0 {
		for _, f := range req.Fields {
			k := normalizeFieldKey(f.Key)
			if (k == "base_url" || k == "endpoint" || k == "token_url") && f.Value != nil {
				if h := hostFromRaw(*f.Value); h != "" {
					hosts = append(hosts, h)
				}
			}
		}
		hosts = normalizeAllowedHosts(hosts)
	}

	metaFields, sensitiveValues, err := buildFields(req.Fields, nil)
	if err != nil {
		return nil, err
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	rec := SecretRecord{
		ID:            "sec_" + randomHex(6),
		Slug:          slug,
		Name:          name,
		ProviderID:    strings.TrimSpace(req.ProviderID),
		Description:   strings.TrimSpace(req.Description),
		Enabled:       enabled,
		AllowedHosts:  hosts,
		Fields:        metaFields,
		TokenExchange: tokCfg,
		CreatedAt:     now,
		UpdatedAt:     now,
	}

	if err := v.writeSealedMapLocked(rec.ID, sensitiveValues); err != nil {
		return nil, err
	}
	v.records = append(v.records, rec)
	if err := v.saveIndexLocked(); err != nil {
		_ = os.Remove(v.entryPath(rec.ID))
		v.records = v.records[:len(v.records)-1]
		return nil, err
	}
	cp := cloneRecord(rec)
	return &cp, nil
}

// Update modifies metadata and/or rotates field values while preserving omitted sensitive values.
func (v *Vault) Update(idOrSlug string, req UpdateSecretRequest) (*SecretRecord, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.loadLocked(); err != nil {
		return nil, err
	}
	idx := v.findIndexLocked(idOrSlug)
	if idx < 0 {
		return nil, ErrNotFound
	}
	rec := cloneRecord(v.records[idx])

	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			return nil, fmt.Errorf("%w: 密钥名称不能为空", ErrInvalid)
		}
		rec.Name = name
	}
	if req.Slug != nil {
		slug := normalizeSlug(*req.Slug)
		if slug == "" {
			return nil, fmt.Errorf("%w: 密钥标识只能包含字母、数字、下划线或连字符", ErrInvalid)
		}
		for i, other := range v.records {
			if i != idx && strings.EqualFold(other.Slug, slug) {
				return nil, fmt.Errorf("%w: 标识 %q 已被其他密钥使用", ErrConflict, slug)
			}
		}
		rec.Slug = slug
	}
	if req.Description != nil {
		rec.Description = strings.TrimSpace(*req.Description)
	}
	if req.ProviderID != nil {
		rec.ProviderID = strings.TrimSpace(*req.ProviderID)
	}
	if req.Enabled != nil {
		rec.Enabled = *req.Enabled
	}
	if req.AllowedHosts != nil {
		rec.AllowedHosts = normalizeAllowedHosts(*req.AllowedHosts)
	}
	if req.ClearTokenExchange {
		rec.TokenExchange = nil
	} else if req.TokenExchange != nil {
		tokCfg, err := normalizeTokenExchange(req.TokenExchange)
		if err != nil {
			return nil, err
		}
		rec.TokenExchange = tokCfg
	}

	if req.Fields != nil {
		if len(*req.Fields) == 0 {
			return nil, fmt.Errorf("%w: 至少需要保留一个密钥字段", ErrInvalid)
		}
		existingSensitive, err := v.readSealedMapLocked(rec.ID)
		if err != nil {
			return nil, err
		}
		existingAll := make(map[string]string, len(existingSensitive)+len(rec.Fields))
		for _, f := range rec.Fields {
			if !f.Sensitive && f.PublicValue != "" {
				existingAll[f.Key] = f.PublicValue
			}
		}
		for k, val := range existingSensitive {
			existingAll[k] = val
		}

		metaFields, sensitiveValues, err := buildFields(*req.Fields, existingAll)
		if err != nil {
			return nil, err
		}
		if err := v.writeSealedMapLocked(rec.ID, sensitiveValues); err != nil {
			return nil, err
		}
		rec.Fields = metaFields
	}

	rec.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	v.records[idx] = rec
	if err := v.saveIndexLocked(); err != nil {
		return nil, err
	}
	cp := cloneRecord(rec)
	return &cp, nil
}

// Delete removes metadata and wipes the sealed vault file from disk.
func (v *Vault) Delete(idOrSlug string) (*SecretRecord, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.loadLocked(); err != nil {
		return nil, err
	}
	idx := v.findIndexLocked(idOrSlug)
	if idx < 0 {
		return nil, ErrNotFound
	}
	removed := cloneRecord(v.records[idx])
	v.records = append(v.records[:idx], v.records[idx+1:]...)
	if err := v.saveIndexLocked(); err != nil {
		return nil, err
	}
	_ = os.Remove(v.entryPath(removed.ID))
	return &removed, nil
}

// ResolveValues unseals a secret for internal broker use only.
func (v *Vault) ResolveValues(idOrSlug string) (*SecretRecord, map[string]string, map[string]string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.loadLocked(); err != nil {
		return nil, nil, nil, err
	}
	idx := v.findIndexLocked(idOrSlug)
	if idx < 0 {
		return nil, nil, nil, ErrNotFound
	}
	rec := cloneRecord(v.records[idx])
	sensitiveMap, err := v.readSealedMapLocked(rec.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	allValues := make(map[string]string, len(rec.Fields))
	onlySensitive := make(map[string]string)
	for _, f := range rec.Fields {
		if f.Sensitive {
			if val, ok := sensitiveMap[f.Key]; ok && val != "" {
				allValues[f.Key] = val
				onlySensitive[f.Key] = val
			}
		} else if f.PublicValue != "" {
			allValues[f.Key] = f.PublicValue
		}
	}
	return &rec, allValues, onlySensitive, nil
}

// CollectSensitiveValues unseals all sensitive field values in memory strictly for
// local outbound redaction (e.g. browser screenshot/snapshot scrubbing). Callers
// must never log, persist, or return these raw values to any external client.
func (v *Vault) CollectSensitiveValues() map[string]string {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.loadLocked(); err != nil || len(v.records) == 0 {
		return nil
	}
	out := make(map[string]string)
	for _, rec := range v.records {
		sensitiveMap, err := v.readSealedMapLocked(rec.ID)
		if err != nil || len(sensitiveMap) == 0 {
			continue
		}
		prefix := strings.TrimSpace(rec.Slug)
		if prefix == "" {
			prefix = strings.TrimSpace(rec.Name)
		}
		for _, f := range rec.Fields {
			if !f.Sensitive {
				continue
			}
			val := strings.TrimSpace(sensitiveMap[f.Key])
			if len(val) < 6 {
				continue
			}
			label := f.Key
			if prefix != "" {
				label = prefix + "." + f.Key
			}
			out[label] = val
		}
	}
	return out
}

// TouchLastUsed records the most recent successful broker use timestamp.
func (v *Vault) TouchLastUsed(id string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.loadLocked(); err != nil {
		return
	}
	idx := v.findIndexLocked(id)
	if idx < 0 {
		return
	}
	v.records[idx].LastUsedAt = time.Now().UTC().Format(time.RFC3339Nano)
	_ = v.saveIndexLocked()
}

// RecordAudit appends an audit event to the bounded in-memory buffer and audit.jsonl.
func (v *Vault) RecordAudit(rec AuditRecord) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.loadAuditLocked()
	if rec.ID == "" {
		rec.ID = "aud_" + randomHex(6)
	}
	if rec.Timestamp == "" {
		rec.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	}
	v.audit = append(v.audit, rec)
	if len(v.audit) > maxAuditBuffer {
		v.audit = append([]AuditRecord(nil), v.audit[len(v.audit)-maxAuditBuffer:]...)
	}
	if v.dir == "" {
		return
	}
	if err := v.ensureDirLocked(); err != nil {
		return
	}
	if len(v.audit) == maxAuditBuffer {
		var buf strings.Builder
		for _, item := range v.audit {
			if line, err := json.Marshal(item); err == nil {
				buf.Write(line)
				buf.WriteByte('\n')
			}
		}
		_ = writeAtomicPrivateFile(v.dir, v.auditPath(), []byte(buf.String()))
		return
	}
	if line, err := json.Marshal(rec); err == nil {
		f, openErr := os.OpenFile(v.auditPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if openErr == nil {
			_, _ = f.Write(append(line, '\n'))
			_ = f.Close()
		}
	}
}

// ListAudit returns the most recent audit records (newest first).
func (v *Vault) ListAudit(limit int, secretID string) []AuditRecord {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.loadAuditLocked()
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	filterID := strings.TrimSpace(secretID)
	out := make([]AuditRecord, 0, limit)
	for i := len(v.audit) - 1; i >= 0 && len(out) < limit; i-- {
		if filterID != "" && v.audit[i].SecretID != filterID {
			continue
		}
		out = append(out, v.audit[i])
	}
	return out
}

func (v *Vault) loadAuditLocked() {
	if v.auditOk {
		return
	}
	v.auditOk = true
	if v.dir == "" {
		return
	}
	f, err := os.Open(v.auditPath())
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
		var item AuditRecord
		if err := json.Unmarshal([]byte(line), &item); err == nil {
			v.audit = append(v.audit, item)
		}
	}
	if len(v.audit) > maxAuditBuffer {
		v.audit = append([]AuditRecord(nil), v.audit[len(v.audit)-maxAuditBuffer:]...)
	}
}

func (v *Vault) findIndexLocked(idOrSlug string) int {
	target := strings.TrimSpace(idOrSlug)
	if target == "" {
		return -1
	}
	for i := range v.records {
		if v.records[i].ID == target {
			return i
		}
	}
	for i := range v.records {
		if strings.EqualFold(v.records[i].Slug, target) {
			return i
		}
	}
	return -1
}

func normalizeTokenExchange(cfg *TokenExchangeConfig) (*TokenExchangeConfig, error) {
	if cfg == nil {
		return nil, nil
	}
	rawURL := strings.TrimSpace(cfg.URL)
	if rawURL == "" {
		return nil, nil
	}
	method := strings.ToUpper(strings.TrimSpace(cfg.Method))
	if method == "" {
		method = "POST"
	}
	if method != "POST" && method != "GET" {
		return nil, fmt.Errorf("%w: 令牌换取仅支持 POST 或 GET 方法", ErrInvalid)
	}
	ct := strings.ToLower(strings.TrimSpace(cfg.ContentType))
	if ct == "" {
		ct = "json"
	}
	if ct != "json" && ct != "form" {
		return nil, fmt.Errorf("%w: 令牌换取 content_type 仅支持 json 或 form", ErrInvalid)
	}
	tokenPath := strings.TrimSpace(cfg.TokenPath)
	if tokenPath == "" {
		tokenPath = "access_token"
	}
	expiresPath := strings.TrimSpace(cfg.ExpiresInPath)
	if expiresPath == "" {
		expiresPath = "expires_in"
	}
	injectIn := strings.ToLower(strings.TrimSpace(cfg.InjectIn))
	switch injectIn {
	case "", InjectInHeaderBearer:
		injectIn = InjectInHeaderBearer
	case InjectInHeader, InjectInQuery:
	default:
		return nil, fmt.Errorf("%w: 令牌注入位置仅支持 header_bearer、header 或 query", ErrInvalid)
	}
	injectName := strings.TrimSpace(cfg.InjectName)
	if (injectIn == InjectInHeader || injectIn == InjectInQuery) && injectName == "" {
		injectName = "access_token"
	}
	var headers map[string]string
	if len(cfg.Headers) > 0 {
		headers = make(map[string]string, len(cfg.Headers))
		for k, v := range cfg.Headers {
			ck := strings.TrimSpace(k)
			if ck != "" {
				headers[ck] = strings.TrimSpace(v)
			}
		}
	}
	return &TokenExchangeConfig{
		URL:           rawURL,
		Method:        method,
		ContentType:   ct,
		Headers:       headers,
		BodyTemplate:  strings.TrimSpace(cfg.BodyTemplate),
		TokenPath:     tokenPath,
		ExpiresInPath: expiresPath,
		InjectIn:      injectIn,
		InjectName:    injectName,
	}, nil
}

func buildFields(inputs []SecretFieldInput, existing map[string]string) ([]SecretFieldMeta, map[string]string, error) {
	seen := make(map[string]bool, len(inputs))
	meta := make([]SecretFieldMeta, 0, len(inputs))
	sensitive := make(map[string]string)

	for _, raw := range inputs {
		key := normalizeFieldKey(raw.Key)
		if key == "" {
			return nil, nil, fmt.Errorf("%w: 字段键名不能为空且只能包含字母、数字或下划线", ErrInvalid)
		}
		if seen[key] {
			return nil, nil, fmt.Errorf("%w: 字段键名 %q 重复", ErrInvalid, key)
		}
		seen[key] = true

		label := strings.TrimSpace(raw.Label)
		if label == "" {
			label = key
		}
		envName := normalizeEnvName(raw.EnvName)

		var val string
		if raw.Clear {
			val = ""
		} else if raw.Value != nil {
			trimmed := strings.TrimSpace(*raw.Value)
			if trimmed != "" {
				val = trimmed
			} else if raw.Sensitive && existing != nil {
				val = existing[key]
			}
		} else if existing != nil {
			val = existing[key]
		}

		entry := SecretFieldMeta{
			Key:       key,
			Label:     label,
			Sensitive: raw.Sensitive,
			EnvName:   envName,
			HasValue:  val != "",
		}
		if raw.Sensitive {
			if val != "" {
				sensitive[key] = val
				entry.MaskedPreview = MaskValue(val)
			}
		} else {
			entry.PublicValue = val
		}
		meta = append(meta, entry)
	}
	return meta, sensitive, nil
}

func normalizeSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	var b strings.Builder
	lastSep := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastSep = false
			continue
		}
		if r == '_' || r == '-' || r == '.' || unicode.IsSpace(r) {
			if b.Len() > 0 && !lastSep {
				if r == '-' {
					b.WriteByte('-')
				} else {
					b.WriteByte('_')
				}
				lastSep = true
			}
		}
	}
	out := strings.Trim(b.String(), "_-")
	if len(out) > 48 {
		out = strings.Trim(out[:48], "_-")
	}
	return out
}

func normalizeFieldKey(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else if r == '-' || r == '.' || unicode.IsSpace(r) {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if len(out) > 64 {
		out = out[:64]
	}
	return out
}

func normalizeEnvName(raw string) string {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	var b strings.Builder
	for i, r := range s {
		if (r >= 'A' && r <= 'Z') || r == '_' || (i > 0 && r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if r == '-' || r == '.' || unicode.IsSpace(r) {
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "_")
}

func normalizeAllowedHosts(raw []string) []string {
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		h := hostFromRaw(item)
		if h == "" || seen[h] {
			continue
		}
		seen[h] = true
		out = append(out, h)
	}
	return out
}

func hostFromRaw(raw string) string {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return ""
		}
		s = strings.ToLower(strings.TrimSpace(u.Hostname()))
	} else {
		if idx := strings.IndexByte(s, '/'); idx >= 0 {
			s = s[:idx]
		}
		if idx := strings.LastIndexByte(s, ':'); idx >= 0 && !strings.Contains(s, "]") {
			s = s[:idx]
		}
	}
	s = strings.TrimSuffix(strings.TrimSpace(s), ".")
	if s == "" || strings.ContainsAny(s, " \t\r\n@") {
		return ""
	}
	return s
}

func ensureUniqueSlug(base, excludeID string, records []SecretRecord) string {
	exists := func(candidate string) bool {
		for _, r := range records {
			if r.ID == excludeID {
				continue
			}
			if strings.EqualFold(r.Slug, candidate) {
				return true
			}
		}
		return false
	}
	if !exists(base) {
		return base
	}
	for n := 2; n < 1000; n++ {
		candidate := fmt.Sprintf("%s_%d", base, n)
		if !exists(candidate) {
			return candidate
		}
	}
	return base + "_" + randomHex(3)
}

func cloneRecord(r SecretRecord) SecretRecord {
	cp := r
	cp.AllowedHosts = append([]string(nil), r.AllowedHosts...)
	cp.Fields = append([]SecretFieldMeta(nil), r.Fields...)
	if r.TokenExchange != nil {
		tc := *r.TokenExchange
		if len(r.TokenExchange.Headers) > 0 {
			tc.Headers = make(map[string]string, len(r.TokenExchange.Headers))
			for k, v := range r.TokenExchange.Headers {
				tc.Headers[k] = v
			}
		}
		cp.TokenExchange = &tc
	}
	return cp
}

func randomHex(byteLen int) string {
	b := make([]byte, byteLen)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func readPrivateFile(path string, maxSize int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("invalid vault file type")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("invalid vault file permissions")
	}
	if info.Size() > maxSize {
		return nil, errors.New("vault file too large")
	}
	return os.ReadFile(path)
}

func writePrivateFile(dir string, data []byte, commit func(temp string) error) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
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
	if runtime.GOOS != "windows" {
		if err := tmp.Chmod(0o600); err != nil {
			_ = tmp.Close()
			return err
		}
	}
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

func writeAtomicPrivateFile(dir, dest string, data []byte) error {
	return writePrivateFile(dir, data, func(temp string) error {
		if err := os.Rename(temp, dest); err != nil {
			if runtime.GOOS == "windows" {
				_ = os.Remove(dest)
				return os.Rename(temp, dest)
			}
			return err
		}
		return nil
	})
}
