package browser

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

// RedactedHitItem is a safe, non-plaintext summary of one redacted value/category within an event.
type RedactedHitItem struct {
	Placeholder   string `json:"placeholder"`
	CompactLabel  string `json:"compact_label,omitempty"`
	Category      string `json:"category"`       // company | project | person | domain | custom | password | vault | token | phone | id_card | bank_card | email | private_ip | selector | fullpage
	CategoryGroup string `json:"category_group"` // custom | secret | pii | selector
	CategoryLabel string `json:"category_label"` // Chinese display label
	RuleName      string `json:"rule_name"`
	ValueHash     string `json:"value_hash"`
	ValuePreview  string `json:"value_preview"` // Safely masked preview (never raw secret)
	Count         int    `json:"count"`
}

// RedactionSummary is attached to screenshots and DOM snapshots so Agents unambiguously
// understand which regions/phrases were intentionally redacted locally by Astrorder.
type RedactionSummary struct {
	Enabled      bool              `json:"enabled"`
	Redacted     bool              `json:"redacted"`
	Count        int               `json:"count"`
	UniqueValues int               `json:"unique_values"`
	Categories   map[string]int    `json:"categories,omitempty"`
	Placeholders []string          `json:"placeholders,omitempty"`
	Notice       string            `json:"notice,omitempty"`
	Items        []RedactedHitItem `json:"items,omitempty"`
}

type sessionPlaceholderState struct {
	byKey     map[string]string
	seqByKey  map[string]int
	counters  map[string]int
	touchedAt time.Time
}

// RedactionRegistry keeps deterministic session-scoped placeholder mappings so the same
// company name / phone / token maps consistently across screenshots & DOM snapshots.
type RedactionRegistry = redactionRegistry

// NewRedactionRegistry creates a standalone session-scoped placeholder registry for
// cross-package callers (such as Web Sentinel) sharing the global redaction engine.
func NewRedactionRegistry() *RedactionRegistry {
	return newRedactionRegistry()
}

type redactionRegistry struct {
	mu       sync.Mutex
	sessions map[string]*sessionPlaceholderState
}

func newRedactionRegistry() *redactionRegistry {
	return &redactionRegistry{
		sessions: make(map[string]*sessionPlaceholderState),
	}
}

func (r *redactionRegistry) allocate(sessionKey, category, rawValue string) (placeholder string, compact string, hash string) {
	return r.allocateForMode(sessionKey, "label", category, rawValue)
}

func (r *redactionRegistry) allocateForMode(sessionKey, renderMode, category, rawValue string) (placeholder string, compact string, hash string) {
	norm := strings.TrimSpace(rawValue)
	if category != "token" && category != "vault" && category != "password" {
		norm = strings.ToLower(norm)
	}
	sum := sha256.Sum256([]byte(category + "\x00" + norm))
	hash = hex.EncodeToString(sum[:8])

	tag, shortTag := placeholderTags(category)
	mode := strings.ToLower(strings.TrimSpace(renderMode))
	if mode == "" {
		mode = "inline"
	}

	if category == "fullpage" {
		return "[REDACTED:SITE_PROTECTED]", "[R:SITE]", hash
	}

	r.mu.Lock()
	if sessionKey == "" {
		sessionKey = "_global"
	}
	st, ok := r.sessions[sessionKey]
	if !ok {
		if len(r.sessions) >= 512 {
			r.evictOldestLocked()
		}
		st = &sessionPlaceholderState{
			byKey:    make(map[string]string),
			seqByKey: make(map[string]int),
			counters: make(map[string]int),
		}
		r.sessions[sessionKey] = st
	}
	st.touchedAt = time.Now()
	lookupKey := tag + ":" + hash
	seqNum, found := st.seqByKey[lookupKey]
	if !found {
		st.counters[tag]++
		seqNum = st.counters[tag]
		st.seqByKey[lookupKey] = seqNum
	}
	r.mu.Unlock()

	if mode == "inline" {
		rep := GenerateInPlaceReplacement(category, rawValue, seqNum)
		return rep, rep, hash
	}

	if category == "password" {
		return "[REDACTED:PASSWORD]", "[R:PWD]", hash
	}
	ph := fmt.Sprintf("[REDACTED:%s#%d]", tag, seqNum)
	return ph, fmt.Sprintf("[R:%s#%d]", shortTag, seqNum), hash
}

// GenerateInPlaceReplacement generates a natural, unmistakably redacted, exact-character-count
// replacement string preserving the script (Chinese/English/Digits) and punctuation structure
// of rawValue so screenshots never add extra styling or disturb page layout.
// Examples:
//   - "郭路伟" (3 CJK) -> "脱敏词"
//   - "星辰科技" (4 CJK) -> "脱敏脱敏"
//   - "13812345678" -> "13000001111"
//   - "138-1234-5678" -> "130-0000-1111"
//   - "Project-Apollo" -> "Masking-Masked"
//   - "alice@acme.com" -> "masks@mask.com"
func GenerateInPlaceReplacement(category, rawValue string, seqNum int) string {
	if seqNum <= 0 {
		seqNum = 1
	}
	switch strings.ToLower(strings.TrimSpace(category)) {
	case "phone":
		return replacePhonePreserveFormat(rawValue, seqNum)
	case "id_card":
		return fmt.Sprintf("11000019000101%04d", seqNum%10000)
	case "bank_card":
		return replaceBankCardPreserveFormat(rawValue, seqNum)
	case "email":
		return replaceEmailPreserveLen(rawValue, seqNum)
	case "private_ip":
		return replacePrivateIPPreserveLen(rawValue, seqNum)
	case "token", "vault":
		return replaceTokenPreserveLen(rawValue, seqNum)
	case "password":
		n := len([]rune(rawValue))
		if n < 6 {
			n = 6
		}
		if n > 16 {
			n = 16
		}
		return strings.Repeat("•", n)
	default:
		return replaceMixedSegments(rawValue, seqNum)
	}
}

func replaceChineseLen(n int) string {
	switch {
	case n <= 0:
		return ""
	case n == 1:
		return "敏"
	case n == 2:
		return "脱敏"
	case n == 3:
		return "脱敏词"
	case n == 4:
		return "脱敏脱敏"
	default:
		out := strings.Repeat("脱敏", n/2)
		if n%2 == 1 {
			out += "词"
		}
		return out
	}
}

var englishExactWords = map[int]string{
	1:  "x",
	2:  "rx",
	3:  "red",
	4:  "mask",
	5:  "masks",
	6:  "masked",
	7:  "masking",
	8:  "redacted",
	9:  "redacting",
	10: "maskedword",
	11: "maskedvalue",
	12: "redactedword",
	13: "redactedvalue",
	14: "redactedstring",
}

func applyEnglishCase(word string, style int) string {
	if word == "" {
		return ""
	}
	switch style {
	case 2: // ALL UPPER
		return strings.ToUpper(word)
	case 1: // Title Case
		return strings.ToUpper(word[:1]) + word[1:]
	default:
		return word
	}
}

func replaceEnglishLen(n int, style int) string {
	if n <= 0 {
		return ""
	}
	if w, ok := englishExactWords[n]; ok {
		return applyEnglishCase(w, style)
	}
	var b strings.Builder
	b.Grow(n)
	rem := n
	for rem > 14 {
		b.WriteString("redacted")
		rem -= 8
	}
	if rem > 0 {
		if w, ok := englishExactWords[rem]; ok {
			b.WriteString(w)
		} else {
			b.WriteString(strings.Repeat("x", rem))
		}
	}
	return applyEnglishCase(b.String(), style)
}

func replaceDigitsLen(n int, seqNum int) string {
	if n <= 0 {
		return ""
	}
	d := byte('0' + ((seqNum-1)%9 + 1))
	if n == 1 {
		return string([]byte{d})
	}
	tail := fmt.Sprintf("%d", seqNum)
	if len(tail) >= n {
		return tail[len(tail)-n:]
	}
	return strings.Repeat("0", n-len(tail)) + tail
}

func replaceMixedSegments(raw string, seqNum int) string {
	runes := []rune(raw)
	if len(runes) == 0 {
		return "脱敏词"
	}
	var out strings.Builder
	out.Grow(len(raw))

	const (
		segOther = 0
		segCJK   = 1
		segLatin = 2
		segDigit = 3
	)
	classify := func(r rune) int {
		switch {
		case unicode.Is(unicode.Han, r):
			return segCJK
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
			return segLatin
		case r >= '0' && r <= '9':
			return segDigit
		default:
			return segOther
		}
	}

	i := 0
	for i < len(runes) {
		kind := classify(runes[i])
		j := i + 1
		for j < len(runes) && classify(runes[j]) == kind {
			j++
		}
		seg := runes[i:j]
		switch kind {
		case segCJK:
			out.WriteString(replaceChineseLen(len(seg)))
		case segLatin:
			allUpper := true
			firstUpper := seg[0] >= 'A' && seg[0] <= 'Z'
			for _, r := range seg {
				if r >= 'a' && r <= 'z' {
					allUpper = false
					break
				}
			}
			style := 0
			if allUpper && len(seg) > 1 {
				style = 2
			} else if firstUpper {
				style = 1
			}
			out.WriteString(replaceEnglishLen(len(seg), style))
		case segDigit:
			out.WriteString(replaceDigitsLen(len(seg), seqNum))
		default:
			for _, r := range seg {
				out.WriteRune(r)
			}
		}
		i = j
	}
	return out.String()
}

func replacePhonePreserveFormat(raw string, seqNum int) string {
	var synth string
	if seqNum >= 1 && seqNum <= 9 {
		d := byte('0' + seqNum)
		synth = "1300000" + string([]byte{d, d, d, d})
	} else {
		synth = fmt.Sprintf("1300000%04d", seqNum%10000)
	}
	return injectDigitsPreserveFormat(raw, synth)
}

func replaceBankCardPreserveFormat(raw string, seqNum int) string {
	digitCount := len(extractDigits(raw))
	if digitCount < 8 {
		digitCount = 16
	}
	suffix := fmt.Sprintf("%04d", seqNum%10000)
	prefix := "6200"
	if digitCount <= len(prefix)+len(suffix) {
		synth := strings.Repeat("0", digitCount)
		return injectDigitsPreserveFormat(raw, synth)
	}
	synth := prefix + strings.Repeat("0", digitCount-len(prefix)-len(suffix)) + suffix
	return injectDigitsPreserveFormat(raw, synth)
}

func injectDigitsPreserveFormat(raw, synthDigits string) string {
	if raw == "" {
		return synthDigits
	}
	var out strings.Builder
	out.Grow(len(raw))
	di := 0
	for _, r := range raw {
		if r >= '0' && r <= '9' {
			if di < len(synthDigits) {
				out.WriteByte(synthDigits[di])
				di++
			} else {
				out.WriteByte('0')
			}
		} else {
			out.WriteRune(r)
		}
	}
	if di == 0 {
		return synthDigits
	}
	return out.String()
}

func replaceEmailPreserveLen(raw string, seqNum int) string {
	parts := strings.SplitN(raw, "@", 2)
	if len(parts) != 2 {
		return replaceMixedSegments(raw, seqNum)
	}
	local := parts[0]
	domain := parts[1]
	newLocal := replaceEnglishLen(len([]rune(local)), 0)
	if len([]rune(local)) == 0 {
		newLocal = "mask"
	}
	domParts := strings.Split(domain, ".")
	if len(domParts) >= 2 {
		for i := 0; i < len(domParts)-1; i++ {
			domParts[i] = replaceEnglishLen(len([]rune(domParts[i])), 0)
		}
		tld := strings.ToLower(domParts[len(domParts)-1])
		switch tld {
		case "com", "cn", "net", "org", "io", "dev", "gov", "edu":
			domParts[len(domParts)-1] = tld
		default:
			domParts[len(domParts)-1] = replaceEnglishLen(len([]rune(tld)), 0)
		}
		return newLocal + "@" + strings.Join(domParts, ".")
	}
	return newLocal + "@" + replaceEnglishLen(len([]rune(domain)), 0)
}

func replacePrivateIPPreserveLen(raw string, seqNum int) string {
	parts := strings.Split(raw, ".")
	if len(parts) != 4 {
		return replaceMixedSegments(raw, seqNum)
	}
	out := make([]string, 4)
	for i, p := range parts {
		n := len(p)
		switch i {
		case 0:
			if n == 2 {
				out[i] = "10"
			} else if n == 3 {
				out[i] = "192"
			} else {
				out[i] = replaceDigitsLen(n, 1)
			}
		case 3:
			out[i] = replaceDigitsLen(n, seqNum)
		default:
			out[i] = strings.Repeat("0", n)
		}
	}
	return strings.Join(out, ".")
}

func replaceTokenPreserveLen(raw string, seqNum int) string {
	if strings.Contains(raw, "PRIVATE KEY-----") {
		return "-----REDACTED PRIVATE KEY-----"
	}
	n := len([]rune(raw))
	if n <= 0 {
		return "REDACTED"
	}
	prefix := "REDACTED_KEY_"
	if n >= len(prefix)+1 {
		tail := fmt.Sprintf("%d", seqNum)
		rem := n - len(prefix)
		if len(tail) >= rem {
			return prefix + tail[len(tail)-rem:]
		}
		return prefix + strings.Repeat("0", rem-len(tail)) + tail
	}
	return replaceEnglishLen(n, 2)
}

func (r *redactionRegistry) evictOldestLocked() {
	var oldestKey string
	var oldestTime time.Time
	for k, v := range r.sessions {
		if oldestKey == "" || v.touchedAt.Before(oldestTime) {
			oldestKey = k
			oldestTime = v.touchedAt
		}
	}
	if oldestKey != "" {
		delete(r.sessions, oldestKey)
	}
}

func placeholderTags(category string) (tag string, shortTag string) {
	switch category {
	case "company":
		return "CORP", "CORP"
	case "project":
		return "PROJ", "PROJ"
	case "person":
		return "PERSON", "PER"
	case "domain":
		return "DOMAIN", "DOM"
	case "custom":
		return "WORD", "W"
	case "password":
		return "PASSWORD", "PWD"
	case "vault":
		return "SECRET", "SEC"
	case "token":
		return "TOKEN", "TOK"
	case "phone":
		return "PHONE", "TEL"
	case "id_card":
		return "IDCARD", "ID"
	case "bank_card":
		return "BANK", "CARD"
	case "email":
		return "EMAIL", "MAIL"
	case "private_ip":
		return "IP", "IP"
	case "selector":
		return "FIELD", "FLD"
	case "fullpage":
		return "SITE_PROTECTED", "SITE"
	default:
		return "SENSITIVE", "RED"
	}
}

func categoryMeta(category string) (group string, label string) {
	switch category {
	case "company":
		return "custom", "公司数据"
	case "project":
		return "custom", "项目信息"
	case "person":
		return "custom", "人员姓名"
	case "domain":
		return "custom", "内部域名"
	case "custom":
		return "custom", "你的词"
	case "password":
		return "secret", "密码"
	case "vault":
		return "secret", "密钥库"
	case "token":
		return "secret", "机密凭据"
	case "phone":
		return "pii", "手机号"
	case "id_card":
		return "pii", "身份证"
	case "bank_card":
		return "pii", "银行卡"
	case "email":
		return "pii", "邮箱"
	case "private_ip":
		return "pii", "内网IP"
	case "selector":
		return "selector", "页面元素"
	case "fullpage":
		return "selector", "整页保护"
	default:
		return "custom", "敏感内容"
	}
}

func maskValuePreview(category, raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "••••"
	}
	switch category {
	case "password":
		return "••••••"
	case "vault", "token":
		r := []rune(s)
		if len(r) <= 6 {
			return "••••••"
		}
		return string(r[:3]) + "••••" + string(r[len(r)-2:])
	case "phone":
		digits := extractDigits(s)
		if len(digits) == 11 {
			return digits[:3] + "****" + digits[7:]
		}
		return "1** **** ****"
	case "id_card":
		r := []rune(s)
		if len(r) >= 14 {
			return string(r[:3]) + "***********" + string(r[len(r)-4:])
		}
		return "****"
	case "bank_card":
		digits := extractDigits(s)
		if len(digits) >= 12 {
			return digits[:4] + " **** **** " + digits[len(digits)-4:]
		}
		return "**** ****"
	case "email":
		parts := strings.SplitN(s, "@", 2)
		if len(parts) == 2 {
			lr := []rune(parts[0])
			head := "*"
			if len(lr) >= 1 {
				head = string(lr[:1]) + "***"
			}
			return head + "@***"
		}
		return "***@***"
	case "selector":
		if len([]rune(s)) > 24 {
			return string([]rune(s)[:24]) + "…"
		}
		return s
	case "fullpage":
		return s
	default:
		r := []rune(s)
		n := len(r)
		if n <= 1 {
			return "*"
		}
		if n == 2 {
			return string(r[:1]) + "*"
		}
		if n <= 5 {
			return string(r[:1]) + strings.Repeat("*", n-2) + string(r[n-1:])
		}
		return string(r[:2]) + "***" + string(r[n-1:])
	}
}

func extractDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Built-in compiled regexes (strictly Go RE2 compatible).
var (
	reTokenPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`),
		regexp.MustCompile(`\b(?:sk-ant-[A-Za-z0-9_-]{16,}|sk-proj-[A-Za-z0-9_-]{16,}|sk-[A-Za-z0-9_-]{20,})\b`),
		regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})\b`),
		regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
		regexp.MustCompile(`\b(?:xox[baprs]-[A-Za-z0-9-]{16,}|AIza[0-9A-Za-z_-]{30,})\b`),
		regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{12,}\.eyJ[A-Za-z0-9_-]{12,}\.[A-Za-z0-9_-]{12,}\b`),
		regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]{20,}\b`),
		regexp.MustCompile(`://[^\s:/@]{1,64}:[^\s/@]{4,64}@`),
	}
	rePhoneCN    = regexp.MustCompile(`1[3-9]\d(?:[-\s]?\d{4}){2}`)
	reIDCardCN   = regexp.MustCompile(`[1-9]\d{5}(?:19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])\d{3}[\dXx]`)
	reBankCard   = regexp.MustCompile(`[3456]\d{3}(?:[-\s]?\d{4}){3}(?:[-\s]?\d{1,3})?`)
	reEmail      = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,12}`)
	rePrivateIP  = regexp.MustCompile(`\b(?:10\.(?:\d{1,3}\.){2}\d{1,3}|192\.168\.\d{1,3}\.\d{1,3}|172\.(?:1[6-9]|2\d|3[0-1])\.\d{1,3}\.\d{1,3})\b`)
)

func isDigitByte(b byte) bool {
	return b >= '0' && b <= '9'
}

func isValidChineseIDCard(s string) bool {
	if len(s) != 18 {
		return false
	}
	weights := [17]int{7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2}
	checkChars := "10X98765432"
	sum := 0
	for i := 0; i < 17; i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
		sum += int(s[i]-'0') * weights[i]
	}
	expected := checkChars[sum%11]
	actual := s[17]
	if actual == 'x' {
		actual = 'X'
	}
	return actual == expected
}

func isValidLuhnCard(s string) bool {
	digits := extractDigits(s)
	n := len(digits)
	if n < 16 || n > 19 {
		return false
	}
	sum := 0
	alt := false
	for i := n - 1; i >= 0; i-- {
		d := int(digits[i] - '0')
		if alt {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		alt = !alt
	}
	return sum%10 == 0
}

type textSpanMatch struct {
	Start    int
	End      int
	Category string
	RuleName string
	Value    string
}

func findTextMatches(text string, cfg RedactionConfig, vaultSecrets map[string]string) []textSpanMatch {
	if text == "" {
		return nil
	}
	var rawMatches []textSpanMatch

	addSpan := func(start, end int, category, ruleName string) {
		if start < 0 || end <= start || end > len(text) {
			return
		}
		rawMatches = append(rawMatches, textSpanMatch{
			Start:    start,
			End:      end,
			Category: category,
			RuleName: ruleName,
			Value:    text[start:end],
		})
	}

	// 1. Custom user terms ("你的词" - company names, project codenames, client names, custom regexes)
	for _, term := range cfg.CustomTerms {
		if !term.Enabled || strings.TrimSpace(term.Pattern) == "" {
			continue
		}
		ruleLabel := term.Label
		if ruleLabel == "" {
			_, ruleLabel = categoryMeta(term.Category)
		}
		if term.IsRegex {
			pat := term.Pattern
			if !term.CaseSensitive && !strings.HasPrefix(pat, "(?i)") {
				pat = "(?i)" + pat
			}
			re, err := regexp.Compile(pat)
			if err != nil {
				continue
			}
			for _, loc := range re.FindAllStringIndex(text, 200) {
				addSpan(loc[0], loc[1], term.Category, ruleLabel)
			}
		} else {
			needle := term.Pattern
			hay := text
			if !term.CaseSensitive {
				needle = strings.ToLower(needle)
				hay = strings.ToLower(text)
			}
			if needle == "" {
				continue
			}
			// Guard against invalid byte index mapping when lowercasing changes byte length
			if len(hay) == len(text) {
				offset := 0
				for offset < len(hay) {
					idx := strings.Index(hay[offset:], needle)
					if idx < 0 {
						break
					}
					start := offset + idx
					end := start + len(needle)
					addSpan(start, end, term.Category, ruleLabel)
					offset = end
				}
			} else {
				re, err := regexp.Compile("(?i)" + regexp.QuoteMeta(term.Pattern))
				if err == nil {
					for _, loc := range re.FindAllStringIndex(text, 200) {
						addSpan(loc[0], loc[1], term.Category, ruleLabel)
					}
				}
			}
		}
	}

	// 2. Vault secrets (unsealed in memory only)
	if cfg.BuiltinRules.VaultSecrets && len(vaultSecrets) > 0 {
		type kv struct {
			label string
			val   string
		}
		sorted := make([]kv, 0, len(vaultSecrets))
		for k, v := range vaultSecrets {
			if len(v) >= 6 {
				sorted = append(sorted, kv{label: k, val: v})
			}
		}
		sort.Slice(sorted, func(i, j int) bool { return len(sorted[i].val) > len(sorted[j].val) })
		for _, item := range sorted {
			offset := 0
			for offset < len(text) {
				idx := strings.Index(text[offset:], item.val)
				if idx < 0 {
					break
				}
				start := offset + idx
				end := start + len(item.val)
				addSpan(start, end, "vault", "密钥库:"+item.label)
				offset = end
			}
		}
	}

	// 3. Built-in secrets & tokens
	if cfg.BuiltinRules.SecretsAndTokens {
		for _, re := range reTokenPatterns {
			for _, loc := range re.FindAllStringIndex(text, 100) {
				addSpan(loc[0], loc[1], "token", "机密凭据")
			}
		}
	}

	// 4. Built-in PII rules (strict boundary & checksum verification)
	if cfg.BuiltinRules.IDCard {
		for _, loc := range reIDCardCN.FindAllStringIndex(text, 100) {
			if (loc[0] > 0 && isDigitByte(text[loc[0]-1])) || (loc[1] < len(text) && isDigitByte(text[loc[1]])) {
				continue
			}
			if isValidChineseIDCard(text[loc[0]:loc[1]]) {
				addSpan(loc[0], loc[1], "id_card", "身份证号")
			}
		}
	}
	if cfg.BuiltinRules.BankCard {
		for _, loc := range reBankCard.FindAllStringIndex(text, 100) {
			if (loc[0] > 0 && isDigitByte(text[loc[0]-1])) || (loc[1] < len(text) && isDigitByte(text[loc[1]])) {
				continue
			}
			if isValidLuhnCard(text[loc[0]:loc[1]]) {
				addSpan(loc[0], loc[1], "bank_card", "银行卡号")
			}
		}
	}
	if cfg.BuiltinRules.Phone {
		for _, loc := range rePhoneCN.FindAllStringIndex(text, 100) {
			if (loc[0] > 0 && isDigitByte(text[loc[0]-1])) || (loc[1] < len(text) && isDigitByte(text[loc[1]])) {
				continue
			}
			addSpan(loc[0], loc[1], "phone", "手机号")
		}
	}
	if cfg.BuiltinRules.Email {
		for _, loc := range reEmail.FindAllStringIndex(text, 100) {
			addSpan(loc[0], loc[1], "email", "邮箱")
		}
	}
	if cfg.BuiltinRules.PrivateIP {
		for _, loc := range rePrivateIP.FindAllStringIndex(text, 100) {
			addSpan(loc[0], loc[1], "private_ip", "内网IP")
		}
	}

	if len(rawMatches) == 0 {
		return nil
	}

	// Sort by start asc, longer span first, then deduplicate overlaps
	sort.SliceStable(rawMatches, func(i, j int) bool {
		if rawMatches[i].Start != rawMatches[j].Start {
			return rawMatches[i].Start < rawMatches[j].Start
		}
		return (rawMatches[i].End - rawMatches[i].Start) > (rawMatches[j].End - rawMatches[j].Start)
	})

	resolved := make([]textSpanMatch, 0, len(rawMatches))
	lastEnd := 0
	for _, m := range rawMatches {
		if m.Start < lastEnd {
			continue
		}
		resolved = append(resolved, m)
		lastEnd = m.End
	}
	return resolved
}

// RedactText replaces all matched sensitive spans in text with explicit deterministic placeholders.
func RedactText(
	reg *redactionRegistry,
	sessionKey string,
	text string,
	cfg RedactionConfig,
	vaultSecrets map[string]string,
	acc map[string]*RedactedHitItem,
) string {
	if !cfg.Enabled || text == "" {
		return text
	}
	if reg == nil {
		reg = newRedactionRegistry()
	}
	matches := findTextMatches(text, cfg, vaultSecrets)
	if len(matches) == 0 {
		return text
	}
	var out strings.Builder
	out.Grow(len(text) + len(matches)*16)
	cursor := 0
	for _, m := range matches {
		if m.Start > cursor {
			out.WriteString(text[cursor:m.Start])
		}
		ph, compact, hash := reg.allocateForMode(sessionKey, cfg.RenderMode, m.Category, m.Value)
		out.WriteString(ph)
		cursor = m.End

		if acc != nil {
			group, catLabel := categoryMeta(m.Category)
			key := ph + "|" + hash
			if existing, ok := acc[key]; ok {
				existing.Count++
			} else {
				acc[key] = &RedactedHitItem{
					Placeholder:   ph,
					CompactLabel:  compact,
					Category:      m.Category,
					CategoryGroup: group,
					CategoryLabel: catLabel,
					RuleName:      m.RuleName,
					ValueHash:     hash,
					ValuePreview:  maskValuePreview(m.Category, m.Value),
					Count:         1,
				}
			}
		}
	}
	if cursor < len(text) {
		out.WriteString(text[cursor:])
	}
	return out.String()
}

// BuildRedactionSummary converts an accumulated hit map into a structured RedactionSummary.
func BuildRedactionSummary(enabled bool, itemsMap map[string]*RedactedHitItem, kindLabel string) *RedactionSummary {
	return buildRedactionSummary(enabled, itemsMap, kindLabel)
}

func buildRedactionSummary(enabled bool, itemsMap map[string]*RedactedHitItem, kindLabel string) *RedactionSummary {
	summary := &RedactionSummary{
		Enabled: enabled,
	}
	if len(itemsMap) == 0 {
		return summary
	}
	items := make([]RedactedHitItem, 0, len(itemsMap))
	cats := make(map[string]int)
	placeholders := make([]string, 0, len(itemsMap))
	total := 0
	for _, item := range itemsMap {
		items = append(items, *item)
		total += item.Count
		cats[item.CategoryLabel] += item.Count
		placeholders = append(placeholders, item.Placeholder)
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Count != items[j].Count {
			return items[i].Count > items[j].Count
		}
		return items[i].Placeholder < items[j].Placeholder
	})
	sort.Strings(placeholders)
	if len(placeholders) > 12 {
		placeholders = placeholders[:12]
	}

	summary.Redacted = true
	summary.Count = total
	summary.UniqueValues = len(items)
	summary.Categories = cats
	summary.Placeholders = placeholders
	summary.Items = items

	sample := strings.Join(placeholders[:minInt(3, len(placeholders))], "、")
	summary.Notice = fmt.Sprintf(
		"本%s已由星序在本机完成敏感信息原地文字脱敏（共替换 %d 处，含 %s）。这些脱敏词/占位符代表已受保护的公司、个人或机密数据，并非真实信息或页面异常，请勿当作真实值使用，切勿猜测原文。",
		kindLabel, total, sample,
	)
	return summary
}

// RedactSnapshotPayload scrubs DOM snapshot text, title, and interactive element labels/values
// using the exact same deterministic session placeholders as screenshots.
func RedactSnapshotPayload(
	reg *redactionRegistry,
	sessionKey string,
	payload map[string]any,
	cfg RedactionConfig,
	vaultSecrets map[string]string,
) *RedactionSummary {
	if payload == nil || !cfg.Enabled {
		return &RedactionSummary{Enabled: cfg.Enabled}
	}
	pageURL, _ := payload["url"].(string)
	if isSiteRedactionDisabled(pageURL, cfg) {
		return &RedactionSummary{Enabled: true}
	}

	acc := make(map[string]*RedactedHitItem)
	if title, ok := payload["title"].(string); ok && title != "" {
		payload["title"] = RedactText(reg, sessionKey, title, cfg, vaultSecrets, acc)
	}
	if text, ok := payload["text"].(string); ok && text != "" {
		payload["text"] = RedactText(reg, sessionKey, text, cfg, vaultSecrets, acc)
	}
	if elems, ok := payload["elements"].([]any); ok {
		for _, raw := range elems {
			m, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			// Always hide password input values in snapshots
			inputType, _ := m["type"].(string)
			if strings.EqualFold(inputType, "password") && cfg.BuiltinRules.PasswordInputs {
				if val, _ := m["value"].(string); val != "" {
					ph, compact, hash := reg.allocateForMode(sessionKey, cfg.RenderMode, "password", val)
					m["value"] = ph
					key := ph + "|" + hash
					if ex, ok := acc[key]; ok {
						ex.Count++
					} else {
						acc[key] = &RedactedHitItem{
							Placeholder:   ph,
							CompactLabel:  compact,
							Category:      "password",
							CategoryGroup: "secret",
							CategoryLabel: "密码",
							RuleName:      "密码输入框",
							ValueHash:     hash,
							ValuePreview:  "••••••",
							Count:         1,
						}
					}
				}
			}
			for _, field := range []string{"text", "label", "name", "value", "placeholder", "aria_label"} {
				if val, ok := m[field].(string); ok && val != "" {
					m[field] = RedactText(reg, sessionKey, val, cfg, vaultSecrets, acc)
				}
			}
		}
	}

	summary := buildRedactionSummary(true, acc, "页面快照")
	if summary.Redacted {
		payload["redaction"] = summary
	}
	return summary
}

func isSiteRedactionDisabled(pageURL string, cfg RedactionConfig) bool {
	host := ExtractDomain(pageURL)
	if host == "" {
		return false
	}
	for _, sr := range cfg.SiteRules {
		if sr.Enabled && sr.Disabled && MatchSiteHost(host, sr.HostPattern) {
			return true
		}
	}
	return false
}

// MatchSiteRedactionPolicy evaluates configured site rules against pageURL.
func MatchSiteRedactionPolicy(pageURL string, cfg RedactionConfig) (selectors []string, fullPage bool, disabled bool) {
	return matchingSitePolicy(pageURL, cfg)
}

func matchingSitePolicy(pageURL string, cfg RedactionConfig) (selectors []string, fullPage bool, disabled bool) {
	host := ExtractDomain(pageURL)
	if host == "" {
		return nil, false, false
	}
	for _, sr := range cfg.SiteRules {
		if !sr.Enabled || !MatchSiteHost(host, sr.HostPattern) {
			continue
		}
		if sr.Disabled {
			disabled = true
			return nil, false, true
		}
		if sr.FullPageMask {
			fullPage = true
		}
		selectors = append(selectors, sr.Selectors...)
	}
	return selectors, fullPage, false
}

type cdpScanSpec struct {
	PasswordInputs   bool                   `json:"password_inputs"`
	SecretsAndTokens bool                   `json:"secrets_and_tokens"`
	Phone            bool                   `json:"phone"`
	IDCard           bool                   `json:"id_card"`
	BankCard         bool                   `json:"bank_card"`
	Email            bool                   `json:"email"`
	PrivateIP        bool                   `json:"private_ip"`
	Selectors        []string               `json:"selectors"`
	CustomTerms      []cdpScanTermSpec      `json:"custom_terms"`
	VaultLiterals    []cdpScanVaultSpec     `json:"vault_literals"`
}

type cdpScanTermSpec struct {
	Pattern       string `json:"pattern"`
	Category      string `json:"category"`
	Label         string `json:"label"`
	IsRegex       bool   `json:"is_regex"`
	CaseSensitive bool   `json:"case_sensitive"`
}

type cdpScanVaultSpec struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type cdpScanResult struct {
	DPR     float64        `json:"dpr"`
	VW      float64        `json:"vw"`
	VH      float64        `json:"vh"`
	Matches []cdpScanMatch `json:"matches"`
}

type cdpScanMatch struct {
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	W        float64 `json:"w"`
	H        float64 `json:"h"`
	Category string  `json:"category"`
	RuleName string  `json:"rule_name"`
	Value    string  `json:"value"`
}

// Read-only DOM + Range.getClientRects() viewport geometry scanner.
// Zero DOM mutation, zero style changes, zero page flicker.
const cdpRedactionScanScript = `(function(spec){
  const vw = window.innerWidth || document.documentElement.clientWidth || 1280;
  const vh = window.innerHeight || document.documentElement.clientHeight || 800;
  const dpr = window.devicePixelRatio || 1;
  const matches = [];
  const MAX_MATCHES = 180;

  function visibleRect(r) {
    if (!r || r.width < 2 || r.height < 2) return null;
    const x1 = Math.max(0, r.left);
    const y1 = Math.max(0, r.top);
    const x2 = Math.min(vw, r.right);
    const y2 = Math.min(vh, r.bottom);
    if (x2 - x1 < 2 || y2 - y1 < 2) return null;
    return { x: x1, y: y1, w: x2 - x1, h: y2 - y1 };
  }

  function pushBox(r, category, ruleName, value) {
    if (matches.length >= MAX_MATCHES) return;
    const vr = visibleRect(r);
    if (!vr) return;
    matches.push({ x: vr.x, y: vr.y, w: vr.w, h: vr.h, category, rule_name: ruleName, value: String(value || '').slice(0, 512) });
  }

  function isElemVisible(el) {
    if (!el || el.nodeType !== 1) return false;
    const st = window.getComputedStyle(el);
    if (!st || st.display === 'none' || st.visibility === 'hidden' || parseFloat(st.opacity) === 0) return false;
    return true;
  }

  // 1. Custom site CSS selectors
  if (Array.isArray(spec.selectors)) {
    for (const sel of spec.selectors) {
      if (!sel || matches.length >= MAX_MATCHES) continue;
      try {
        const nodes = document.querySelectorAll(sel);
        for (let i = 0; i < nodes.length && matches.length < MAX_MATCHES; i++) {
          const el = nodes[i];
          if (!isElemVisible(el)) continue;
          pushBox(el.getBoundingClientRect(), 'selector', '选择器:' + sel, sel);
        }
      } catch (_) {}
    }
  }

  // 2. Password & sensitive autocomplete inputs
  if (spec.password_inputs) {
    const sensAuto = new Set(['current-password', 'new-password', 'one-time-code', 'cc-number', 'cc-csc', 'cc-exp']);
    const inputs = document.querySelectorAll('input, textarea');
    for (let i = 0; i < inputs.length && matches.length < MAX_MATCHES; i++) {
      const el = inputs[i];
      if (!isElemVisible(el)) continue;
      const typ = (el.getAttribute('type') || '').toLowerCase();
      const ac = (el.getAttribute('autocomplete') || '').toLowerCase().trim();
      if (typ === 'password' || sensAuto.has(ac)) {
        const val = el.value || '';
        if (val.length > 0 || typ === 'password') {
          pushBox(el.getBoundingClientRect(), 'password', typ === 'password' ? '密码输入框' : '敏感输入框:' + ac, val || 'password-field');
        }
      }
    }
  }

  // Build text matchers
  const customMatchers = [];
  if (Array.isArray(spec.custom_terms)) {
    for (const t of spec.custom_terms) {
      if (!t || !t.pattern) continue;
      try {
        const flags = t.case_sensitive ? 'g' : 'gi';
        const re = t.is_regex
          ? new RegExp(t.pattern, flags)
          : new RegExp(t.pattern.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), flags);
        customMatchers.push({ re, category: t.category || 'custom', ruleName: t.label || '你的词' });
      } catch (_) {}
    }
  }

  const vaultLiterals = Array.isArray(spec.vault_literals)
    ? spec.vault_literals.filter(v => v && v.value && v.value.length >= 6).sort((a, b) => b.value.length - a.value.length)
    : [];

  const tokenRegexes = spec.secrets_and_tokens ? [
    /\b(?:sk-ant-[A-Za-z0-9_-]{16,}|sk-proj-[A-Za-z0-9_-]{16,}|sk-[A-Za-z0-9_-]{20,})\b/g,
    /\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})\b/g,
    /\bAKIA[0-9A-Z]{16}\b/g,
    /\b(?:xox[baprs]-[A-Za-z0-9-]{16,}|AIza[0-9A-Za-z_-]{30,})\b/g,
    /\beyJ[A-Za-z0-9_-]{12,}\.eyJ[A-Za-z0-9_-]{12,}\.[A-Za-z0-9_-]{12,}\b/g,
    /\bBearer\s+[A-Za-z0-9._~+/=-]{20,}\b/gi,
    /:\/\/[^\s:/@]{1,64}:[^\s/@]{4,64}@/g
  ] : [];

  const rePhone = /1[3-9]\d(?:[-\s]?\d{4}){2}/g;
  const reId = /[1-9]\d{5}(?:19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])\d{3}[\dXx]/g;
  const reBank = /[3456]\d{3}(?:[-\s]?\d{4}){3}(?:[-\s]?\d{1,3})?/g;
  const reEmail = /[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,12}/g;
  const rePrivIP = /\b(?:10\.(?:\d{1,3}\.){2}\d{1,3}|192\.168\.\d{1,3}\.\d{1,3}|172\.(?:1[6-9]|2\d|3[0-1])\.\d{1,3}\.\d{1,3})\b/g;

  function isDigit(ch) { return ch >= '0' && ch <= '9'; }

  function validCNId(s) {
    if (s.length !== 18) return false;
    const w = [7,9,10,5,8,4,2,1,6,3,7,9,10,5,8,4,2];
    const cc = '10X98765432';
    let sum = 0;
    for (let i = 0; i < 17; i++) {
      const d = s.charCodeAt(i) - 48;
      if (d < 0 || d > 9) return false;
      sum += d * w[i];
    }
    return s[17].toUpperCase() === cc[sum % 11];
  }

  function validLuhn(s) {
    const digits = s.replace(/\D/g, '');
    if (digits.length < 16 || digits.length > 19) return false;
    let sum = 0, alt = false;
    for (let i = digits.length - 1; i >= 0; i--) {
      let d = digits.charCodeAt(i) - 48;
      if (alt) { d *= 2; if (d > 9) d -= 9; }
      sum += d;
      alt = !alt;
    }
    return sum % 10 === 0;
  }

  function scanString(str) {
    const spans = [];
    if (!str || str.length < 2) return spans;
    for (const cm of customMatchers) {
      cm.re.lastIndex = 0;
      let m;
      while ((m = cm.re.exec(str)) !== null) {
        if (!m[0]) { cm.re.lastIndex++; continue; }
        spans.push({ start: m.index, end: m.index + m[0].length, category: cm.category, ruleName: cm.ruleName, value: m[0] });
        if (spans.length >= 24) break;
      }
    }
    for (const vl of vaultLiterals) {
      let idx = 0;
      while ((idx = str.indexOf(vl.value, idx)) !== -1) {
        spans.push({ start: idx, end: idx + vl.value.length, category: 'vault', ruleName: '密钥库:' + vl.label, value: vl.value });
        idx += vl.value.length;
        if (spans.length >= 24) break;
      }
    }
    for (const re of tokenRegexes) {
      re.lastIndex = 0;
      let m;
      while ((m = re.exec(str)) !== null) {
        spans.push({ start: m.index, end: m.index + m[0].length, category: 'token', ruleName: '机密凭据', value: m[0] });
        if (spans.length >= 24) break;
      }
    }
    if (spec.id_card) {
      reId.lastIndex = 0;
      let m;
      while ((m = reId.exec(str)) !== null) {
        if ((m.index > 0 && isDigit(str[m.index - 1])) || (m.index + m[0].length < str.length && isDigit(str[m.index + m[0].length]))) continue;
        if (validCNId(m[0])) spans.push({ start: m.index, end: m.index + m[0].length, category: 'id_card', ruleName: '身份证号', value: m[0] });
      }
    }
    if (spec.bank_card) {
      reBank.lastIndex = 0;
      let m;
      while ((m = reBank.exec(str)) !== null) {
        if ((m.index > 0 && isDigit(str[m.index - 1])) || (m.index + m[0].length < str.length && isDigit(str[m.index + m[0].length]))) continue;
        if (validLuhn(m[0])) spans.push({ start: m.index, end: m.index + m[0].length, category: 'bank_card', ruleName: '银行卡号', value: m[0] });
      }
    }
    if (spec.phone) {
      rePhone.lastIndex = 0;
      let m;
      while ((m = rePhone.exec(str)) !== null) {
        if ((m.index > 0 && isDigit(str[m.index - 1])) || (m.index + m[0].length < str.length && isDigit(str[m.index + m[0].length]))) continue;
        spans.push({ start: m.index, end: m.index + m[0].length, category: 'phone', ruleName: '手机号', value: m[0] });
      }
    }
    if (spec.email && str.indexOf('@') !== -1) {
      reEmail.lastIndex = 0;
      let m;
      while ((m = reEmail.exec(str)) !== null) {
        spans.push({ start: m.index, end: m.index + m[0].length, category: 'email', ruleName: '邮箱', value: m[0] });
      }
    }
    if (spec.private_ip) {
      rePrivIP.lastIndex = 0;
      let m;
      while ((m = rePrivIP.exec(str)) !== null) {
        spans.push({ start: m.index, end: m.index + m[0].length, category: 'private_ip', ruleName: '内网IP', value: m[0] });
      }
    }
    if (spans.length <= 1) return spans;
    spans.sort((a, b) => a.start !== b.start ? a.start - b.start : (b.end - b.start) - (a.end - a.start));
    const dedup = [];
    let end = 0;
    for (const s of spans) {
      if (s.start < end) continue;
      dedup.push(s);
      end = s.end;
    }
    return dedup;
  }

  // 3. Visible text input / textarea values
  const valueFields = document.querySelectorAll('input:not([type="password"]):not([type="hidden"]):not([type="checkbox"]):not([type="radio"]), textarea');
  for (let i = 0; i < valueFields.length && matches.length < MAX_MATCHES; i++) {
    const el = valueFields[i];
    if (!isElemVisible(el)) continue;
    const val = el.value || '';
    if (!val) continue;
    const hits = scanString(val);
    if (hits.length > 0) {
      pushBox(el.getBoundingClientRect(), hits[0].category, hits[0].ruleName, hits[0].value);
    }
  }

  // 4. Visible DOM text nodes via TreeWalker + Range.getClientRects()
  if (document.body && matches.length < MAX_MATCHES) {
    const skipTags = new Set(['SCRIPT', 'STYLE', 'NOSCRIPT', 'TEMPLATE', 'HEAD', 'TITLE', 'DESC']);
    const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT, {
      acceptNode(node) {
        const parent = node.parentElement;
        if (!parent || skipTags.has(parent.tagName)) return NodeFilter.FILTER_REJECT;
        if (!node.nodeValue || node.nodeValue.trim().length < 2) return NodeFilter.FILTER_REJECT;
        return NodeFilter.FILTER_ACCEPT;
      }
    });
    const range = document.createRange();
    let scanned = 0;
    let node;
    while ((node = walker.nextNode()) !== null && scanned < 6000 && matches.length < MAX_MATCHES) {
      scanned++;
      const parent = node.parentElement;
      if (!parent || !isElemVisible(parent)) continue;
      const pr = parent.getBoundingClientRect();
      if (pr.bottom < 0 || pr.top > vh || pr.right < 0 || pr.left > vw) continue;
      const text = node.nodeValue || '';
      const hits = scanString(text);
      if (hits.length === 0) continue;
      for (const h of hits) {
        if (matches.length >= MAX_MATCHES) break;
        try {
          range.setStart(node, h.start);
          range.setEnd(node, h.end);
          const rects = range.getClientRects();
          for (let ri = 0; ri < rects.length && matches.length < MAX_MATCHES; ri++) {
            pushBox(rects[ri], h.category, h.ruleName, h.value);
          }
        } catch (_) {
          pushBox(pr, h.category, h.ruleName, h.value);
        }
      }
    }
  }

  return { dpr, vw, vh, matches };
})`

// ScanPageRedactionRects executes the read-only CDP viewport scanner on an already-connected page client.
func ScanPageRedactionRects(
	ctx context.Context,
	client *CDPClient,
	pageURL string,
	cfg RedactionConfig,
	vaultSecrets map[string]string,
) (*cdpScanResult, bool, bool, error) {
	if !cfg.Enabled {
		return nil, false, false, nil
	}
	selectors, fullPage, disabled := matchingSitePolicy(pageURL, cfg)
	if disabled {
		return nil, false, true, nil
	}
	if fullPage {
		return &cdpScanResult{DPR: 1}, true, false, nil
	}

	spec := cdpScanSpec{
		PasswordInputs:   cfg.BuiltinRules.PasswordInputs,
		SecretsAndTokens: cfg.BuiltinRules.SecretsAndTokens,
		Phone:            cfg.BuiltinRules.Phone,
		IDCard:           cfg.BuiltinRules.IDCard,
		BankCard:         cfg.BuiltinRules.BankCard,
		Email:            cfg.BuiltinRules.Email,
		PrivateIP:        cfg.BuiltinRules.PrivateIP,
		Selectors:        selectors,
	}
	for _, t := range cfg.CustomTerms {
		if !t.Enabled || strings.TrimSpace(t.Pattern) == "" {
			continue
		}
		lbl := t.Label
		if lbl == "" {
			_, lbl = categoryMeta(t.Category)
		}
		spec.CustomTerms = append(spec.CustomTerms, cdpScanTermSpec{
			Pattern:       t.Pattern,
			Category:      t.Category,
			Label:         lbl,
			IsRegex:       t.IsRegex,
			CaseSensitive: t.CaseSensitive,
		})
	}
	if cfg.BuiltinRules.VaultSecrets && len(vaultSecrets) > 0 {
		for lbl, val := range vaultSecrets {
			if len(val) >= 6 {
				spec.VaultLiterals = append(spec.VaultLiterals, cdpScanVaultSpec{Label: lbl, Value: val})
			}
		}
	}

	specBytes, err := json.Marshal(spec)
	if err != nil {
		return nil, false, false, err
	}
	scanCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	var scanRes cdpScanResult
	if err := evalJSValue(scanCtx, client, cdpRedactionScanScript+"("+string(specBytes)+")", &scanRes); err != nil {
		return nil, false, false, err
	}
	return &scanRes, false, false, nil
}

// ApplyScreenshotRedaction maps scanned viewport rectangles onto screenshot pixels,
// renders crisp text-replacement pills, and returns the redacted image + summary.
func ApplyScreenshotRedaction(
	reg *redactionRegistry,
	sessionKey string,
	imgBase64 string,
	mimeType string,
	pageURL string,
	cfg RedactionConfig,
	scan *cdpScanResult,
	fullPage bool,
) (outBase64 string, outMime string, summary *RedactionSummary, err error) {
	if !cfg.Enabled || strings.TrimSpace(imgBase64) == "" {
		return imgBase64, mimeType, &RedactionSummary{Enabled: cfg.Enabled}, nil
	}

	acc := make(map[string]*RedactedHitItem)
	if fullPage {
		domain := ExtractDomain(pageURL)
		if domain == "" {
			domain = "protected-site"
		}
		ph, compact, hash := reg.allocate(sessionKey, "fullpage", domain)
		acc[ph+"|"+hash] = &RedactedHitItem{
			Placeholder:   ph,
			CompactLabel:  compact,
			Category:      "fullpage",
			CategoryGroup: "selector",
			CategoryLabel: "整页保护",
			RuleName:      "站点整页保护:" + domain,
			ValueHash:     hash,
			ValuePreview:  domain,
			Count:         1,
		}
		rendered, renderedMime, rErr := RenderRedactedScreenshot(
			imgBase64, mimeType, nil, cfg.RenderMode, cfg.ShowBanner,
			"[REDACTED: SITE PROTECTED]", 1, ph,
		)
		if rErr != nil {
			return imgBase64, mimeType, nil, rErr
		}
		return rendered, renderedMime, buildRedactionSummary(true, acc, "浏览器截图"), nil
	}

	if scan == nil || len(scan.Matches) == 0 {
		return imgBase64, mimeType, &RedactionSummary{Enabled: true}, nil
	}

	scaleX := scan.DPR
	scaleY := scan.DPR
	if scaleX <= 0 {
		scaleX = 1
		scaleY = 1
	}
	// Derive exact CSS->pixel ratio directly from decoded screenshot dimensions when available
	// so high-DPI Windows scaling or browser zoom never causes coordinate drift.
	if scan.VW > 0 && scan.VH > 0 {
		if rawImg, dErr := base64.StdEncoding.DecodeString(strings.TrimSpace(imgBase64)); dErr == nil && len(rawImg) > 0 {
			if cfgImg, _, cErr := image.DecodeConfig(bytes.NewReader(rawImg)); cErr == nil && cfgImg.Width > 0 && cfgImg.Height > 0 {
				rx := float64(cfgImg.Width) / scan.VW
				ry := float64(cfgImg.Height) / scan.VH
				if rx > 0.25 && rx < 5.0 && ry > 0.25 && ry < 5.0 {
					scaleX = rx
					scaleY = ry
				}
			}
		}
	}

	boxes := make([]RedactionBox, 0, len(scan.Matches))
	samplePH := ""
	totalHits := 0
	for _, m := range scan.Matches {
		ph, compact, hash := reg.allocateForMode(sessionKey, cfg.RenderMode, m.Category, m.Value)
		if samplePH == "" {
			samplePH = ph
		}
		group, catLabel := categoryMeta(m.Category)
		key := ph + "|" + hash
		if ex, ok := acc[key]; ok {
			ex.Count++
		} else {
			acc[key] = &RedactedHitItem{
				Placeholder:   ph,
				CompactLabel:  compact,
				Category:      m.Category,
				CategoryGroup: group,
				CategoryLabel: catLabel,
				RuleName:      m.RuleName,
				ValueHash:     hash,
				ValuePreview:  maskValuePreview(m.Category, m.Value),
				Count:         1,
			}
		}
		totalHits++
		cand := RedactionBox{
			X:             int(math.Round(m.X * scaleX)),
			Y:             int(math.Round(m.Y * scaleY)),
			W:             maxInt(4, int(math.Round(m.W*scaleX))),
			H:             maxInt(4, int(math.Round(m.H*scaleY))),
			Placeholder:   ph,
			CompactLabel:  compact,
			CategoryGroup: group,
		}
		// Skip drawing duplicate boxes strictly enclosed inside an already-added outer box (e.g. selector covering cell text)
		enclosed := false
		for _, prev := range boxes {
			if cand.X >= prev.X-4 && cand.Y >= prev.Y-4 && cand.X+cand.W <= prev.X+prev.W+4 && cand.Y+cand.H <= prev.Y+prev.H+4 {
				enclosed = true
				break
			}
		}
		if !enclosed {
			boxes = append(boxes, cand)
		}
	}

	rendered, renderedMime, rErr := RenderRedactedScreenshot(
		imgBase64, mimeType, boxes, cfg.RenderMode, cfg.ShowBanner,
		"", totalHits, samplePH,
	)
	if rErr != nil {
		return imgBase64, mimeType, nil, rErr
	}
	return rendered, renderedMime, buildRedactionSummary(true, acc, "浏览器截图"), nil
}

type inlineReplacementPair struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type inlineApplyPayload struct {
	Replacements []inlineReplacementPair `json:"replacements"`
	Selectors    []string                `json:"selectors"`
}

type inlineApplyResult struct {
	SwappedCount  int            `json:"swapped_count"`
	DPR           float64        `json:"dpr"`
	VW            float64        `json:"vw"`
	VH            float64        `json:"vh"`
	FallbackBoxes []cdpScanMatch `json:"fallback_boxes"`
}

// BuildInlineRedactionPlan computes deterministic equal-length replacement pairs and the
// RedactionSummary from a read-only viewport scan, ready for transient in-place DOM swap.
func BuildInlineRedactionPlan(
	reg *redactionRegistry,
	sessionKey string,
	pageURL string,
	cfg RedactionConfig,
	scan *cdpScanResult,
) (pairs []inlineReplacementPair, selectors []string, summary *RedactionSummary) {
	if !cfg.Enabled || scan == nil || len(scan.Matches) == 0 {
		return nil, nil, &RedactionSummary{Enabled: cfg.Enabled}
	}
	selectors, _, _ = matchingSitePolicy(pageURL, cfg)
	acc := make(map[string]*RedactedHitItem)
	seenFrom := make(map[string]string)

	for _, m := range scan.Matches {
		ph, compact, hash := reg.allocateForMode(sessionKey, "inline", m.Category, m.Value)
		group, catLabel := categoryMeta(m.Category)
		key := ph + "|" + hash
		if ex, ok := acc[key]; ok {
			ex.Count++
		} else {
			acc[key] = &RedactedHitItem{
				Placeholder:   ph,
				CompactLabel:  compact,
				Category:      m.Category,
				CategoryGroup: group,
				CategoryLabel: catLabel,
				RuleName:      m.RuleName,
				ValueHash:     hash,
				ValuePreview:  maskValuePreview(m.Category, m.Value),
				Count:         1,
			}
		}
		// Skip non-text categories (selector & password) from literal string map;
		// selectors are handled directly by DOM selector traversal and passwords are already browser-masked.
		if m.Category == "selector" || m.Category == "password" || m.Value == "" {
			continue
		}
		if _, exists := seenFrom[m.Value]; !exists {
			seenFrom[m.Value] = ph
		}
	}

	pairs = make([]inlineReplacementPair, 0, len(seenFrom))
	for from, to := range seenFrom {
		pairs = append(pairs, inlineReplacementPair{From: from, To: to})
	}
	// Replace longer literal strings first so substrings never shadow full terms.
	sort.SliceStable(pairs, func(i, j int) bool {
		if len(pairs[i].From) != len(pairs[j].From) {
			return len(pairs[i].From) > len(pairs[j].From)
		}
		return pairs[i].From < pairs[j].From
	})

	return pairs, selectors, buildRedactionSummary(true, acc, "浏览器截图")
}

// Atomic transient DOM in-place text replacement script.
// Swaps only visible viewport text nodes & non-password input values in place with exact-length
// replacement words (zero extra CSS styles, zero layout shift, zero DOM events fired),
// installs a 2s failsafe auto-restore timer, and awaits 1 frame paint before screenshot capture.
const cdpApplyInPlaceRedactionScript = `(async function(payload){
  if (typeof window.__astrorderRedactionRestore === 'function') {
    try { window.__astrorderRedactionRestore(); } catch (_) {}
  }
  const vw = window.innerWidth || document.documentElement.clientWidth || 1280;
  const vh = window.innerHeight || document.documentElement.clientHeight || 800;
  const dpr = window.devicePixelRatio || 1;
  const pairs = Array.isArray(payload.replacements) ? payload.replacements.filter(p => p && p.from && p.to) : [];
  const selectors = Array.isArray(payload.selectors) ? payload.selectors.filter(Boolean) : [];
  const restored = [];
  const swappedNodes = new Set();
  const fallbackBoxes = [];

  function isElemVisible(el) {
    if (!el || el.nodeType !== 1) return false;
    const st = window.getComputedStyle(el);
    if (!st || st.display === 'none' || st.visibility === 'hidden' || parseFloat(st.opacity) === 0) return false;
    return true;
  }

  function inViewport(el) {
    const r = el.getBoundingClientRect();
    return r && r.width > 0 && r.height > 0 && r.bottom >= 0 && r.top <= vh && r.right >= 0 && r.left <= vw;
  }

  function replaceChineseLen(n) {
    if (n <= 0) return '';
    if (n === 1) return '敏';
    if (n === 2) return '脱敏';
    if (n === 3) return '脱敏词';
    if (n === 4) return '脱敏脱敏';
    let s = '脱敏'.repeat(Math.floor(n / 2));
    if (n % 2 === 1) s += '词';
    return s;
  }

  const enTable = {
    1:'x',2:'rx',3:'red',4:'mask',5:'masks',6:'masked',7:'masking',8:'redacted',
    9:'redacting',10:'maskedword',11:'maskedvalue',12:'redactedword',13:'redactedvalue',14:'redactedstring'
  };
  function replaceEnglishLen(n, style) {
    if (n <= 0) return '';
    let w = enTable[n];
    if (!w) {
      let rem = n, out = '';
      while (rem > 14) { out += 'redacted'; rem -= 8; }
      w = out + (enTable[rem] || 'x'.repeat(rem));
    }
    if (style === 2) return w.toUpperCase();
    if (style === 1) return w.charAt(0).toUpperCase() + w.slice(1);
    return w;
  }

  function maskFreeTextInPlace(str) {
    if (!str) return str;
    return str.replace(/[\u4e00-\u9fff]+|[A-Za-z]+|[0-9]+/g, function(seg){
      const ch = seg.charCodeAt(0);
      if (ch >= 0x4e00 && ch <= 0x9fff) return replaceChineseLen(seg.length);
      if ((ch >= 65 && ch <= 90) || (ch >= 97 && ch <= 122)) {
        const allUpper = seg.length > 1 && seg === seg.toUpperCase();
        const firstUpper = ch >= 65 && ch <= 90;
        return replaceEnglishLen(seg.length, allUpper ? 2 : (firstUpper ? 1 : 0));
      }
      return '0'.repeat(seg.length);
    });
  }

  function applyPairs(str) {
    if (!str || pairs.length === 0) return str;
    const spans = [];
    for (let pi = 0; pi < pairs.length; pi++) {
      const from = pairs[pi].from;
      const to = pairs[pi].to;
      let idx = 0;
      while ((idx = str.indexOf(from, idx)) !== -1) {
        spans.push({ start: idx, end: idx + from.length, to });
        idx += from.length;
      }
    }
    if (spans.length === 0) return str;
    spans.sort((a, b) => a.start !== b.start ? a.start - b.start : (b.end - b.start) - (a.end - a.start));
    let out = '', cur = 0;
    for (let i = 0; i < spans.length; i++) {
      const s = spans[i];
      if (s.start < cur) continue;
      if (s.start > cur) out += str.slice(cur, s.start);
      out += s.to;
      cur = s.end;
    }
    if (cur < str.length) out += str.slice(cur);
    return out;
  }

  function swapTextNode(node, nextVal) {
    if (!node || swappedNodes.has(node) || node.nodeValue === nextVal) return;
    swappedNodes.add(node);
    restored.push({ kind: 'text', node, orig: node.nodeValue });
    node.nodeValue = nextVal;
  }

  function swapInputValue(el, nextVal) {
    if (!el || swappedNodes.has(el) || el.value === nextVal) return;
    swappedNodes.add(el);
    let ss = null, se = null;
    try {
      if (document.activeElement === el) { ss = el.selectionStart; se = el.selectionEnd; }
    } catch (_) {}
    restored.push({ kind: 'value', el, orig: el.value, ss, se });
    el.value = nextVal;
  }

  // 1. Site CSS selectors: replace text nodes in-place; record pixel fallback only for non-text graphics.
  const skipTags = new Set(['SCRIPT', 'STYLE', 'NOSCRIPT', 'TEMPLATE', 'HEAD', 'TITLE', 'DESC']);
  for (const sel of selectors) {
    try {
      const els = document.querySelectorAll(sel);
      for (let i = 0; i < els.length; i++) {
        const el = els[i];
        if (!isElemVisible(el) || !inViewport(el)) continue;
        let touched = false;
        const tw = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
        let tn;
        while ((tn = tw.nextNode()) !== null) {
          if (!tn.nodeValue || !tn.nodeValue.trim()) continue;
          const next = maskFreeTextInPlace(tn.nodeValue);
          if (next !== tn.nodeValue) {
            swapTextNode(tn, next);
            touched = true;
          }
        }
        if ((el.tagName === 'INPUT' || el.tagName === 'TEXTAREA') && el.type !== 'password' && el.value) {
          swapInputValue(el, maskFreeTextInPlace(el.value));
          touched = true;
        }
        if (!touched) {
          const r = el.getBoundingClientRect();
          const x1 = Math.max(0, r.left), y1 = Math.max(0, r.top);
          const x2 = Math.min(vw, r.right), y2 = Math.min(vh, r.bottom);
          if (x2 - x1 >= 4 && y2 - y1 >= 4) {
            fallbackBoxes.push({ x: x1, y: y1, w: x2 - x1, h: y2 - y1, category: 'selector', rule_name: '选择器:' + sel, value: sel });
          }
        }
      }
    } catch (_) {}
  }

  // 2. Non-password visible inputs & textareas
  if (pairs.length > 0) {
    const inputs = document.querySelectorAll('input:not([type="password"]):not([type="hidden"]):not([type="checkbox"]):not([type="radio"]), textarea');
    for (let i = 0; i < inputs.length; i++) {
      const el = inputs[i];
      if (!isElemVisible(el) || !inViewport(el) || !el.value) continue;
      const next = applyPairs(el.value);
      if (next !== el.value) swapInputValue(el, next);
    }
  }

  // 3. Visible DOM text nodes
  if (document.body && pairs.length > 0) {
    const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT, {
      acceptNode(node) {
        const parent = node.parentElement;
        if (!parent || skipTags.has(parent.tagName)) return NodeFilter.FILTER_REJECT;
        if (!node.nodeValue || node.nodeValue.trim().length < 2) return NodeFilter.FILTER_REJECT;
        return NodeFilter.FILTER_ACCEPT;
      }
    });
    let scanned = 0, node;
    while ((node = walker.nextNode()) !== null && scanned < 6000) {
      scanned++;
      if (swappedNodes.has(node)) continue;
      const parent = node.parentElement;
      if (!parent || !isElemVisible(parent) || !inViewport(parent)) continue;
      const next = applyPairs(node.nodeValue);
      if (next !== node.nodeValue) swapTextNode(node, next);
    }
  }

  let doneRestore = false;
  let failsafeTimer = null;
  function restoreNow() {
    if (doneRestore) return;
    doneRestore = true;
    if (failsafeTimer) { clearTimeout(failsafeTimer); failsafeTimer = null; }
    for (let i = restored.length - 1; i >= 0; i--) {
      const item = restored[i];
      try {
        if (item.kind === 'text') {
          item.node.nodeValue = item.orig;
        } else if (item.kind === 'value') {
          item.el.value = item.orig;
          if (item.ss !== null && document.activeElement === item.el) {
            item.el.setSelectionRange(item.ss, item.se);
          }
        }
      } catch (_) {}
    }
    try { delete window.__astrorderRedactionRestore; } catch (_) { window.__astrorderRedactionRestore = undefined; }
  }

  if (restored.length > 0) {
    window.__astrorderRedactionRestore = restoreNow;
    failsafeTimer = setTimeout(restoreNow, 2000);
    // Force style/layout flush and await 1 paint frame (capped at 24ms for background tabs)
    void (document.body && document.body.offsetHeight);
    await new Promise(resolve => {
      let settled = false;
      const fin = () => { if (!settled) { settled = true; resolve(); } };
      const cap = setTimeout(fin, 24);
      if (typeof requestAnimationFrame === 'function') {
        requestAnimationFrame(() => { clearTimeout(cap); fin(); });
      }
    });
  }

  return { swapped_count: restored.length, dpr, vw, vh, fallback_boxes: fallbackBoxes };
})`

const cdpRestoreInPlaceRedactionScript = `(function(){
  if (typeof window.__astrorderRedactionRestore === 'function') {
    window.__astrorderRedactionRestore();
    return true;
  }
  return false;
})()`

// ApplyInPlaceDOMRedaction performs transient in-place equal-length text replacement in the active
// browser tab before screenshot capture. Callers MUST always defer RestoreInPlaceDOMRedaction(client).
func ApplyInPlaceDOMRedaction(
	ctx context.Context,
	client *CDPClient,
	pairs []inlineReplacementPair,
	selectors []string,
) (*inlineApplyResult, error) {
	if client == nil || (len(pairs) == 0 && len(selectors) == 0) {
		return &inlineApplyResult{}, nil
	}
	payloadBytes, err := json.Marshal(inlineApplyPayload{
		Replacements: pairs,
		Selectors:    selectors,
	})
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var res inlineApplyResult
	if err := evalJSValue(callCtx, client, cdpApplyInPlaceRedactionScript+"("+string(payloadBytes)+")", &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// RestoreInPlaceDOMRedaction immediately restores all text nodes swapped by ApplyInPlaceDOMRedaction.
// Uses a detached short timeout context so cancellation of the caller never leaves the DOM swapped.
func RestoreInPlaceDOMRedaction(client *CDPClient) {
	if client == nil {
		return
	}
	restoreCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var ok bool
	_ = evalJSValue(restoreCtx, client, cdpRestoreInPlaceRedactionScript, &ok)
}

// NormalizeAgentName derives a human-readable Agent name from agent_id / session_key.
func NormalizeAgentName(agentID string) string {
	low := strings.ToLower(strings.TrimSpace(agentID))
	switch {
	case low == "":
		return "Astrorder"
	case strings.Contains(low, "antigravity") || strings.Contains(low, "agy"):
		return "Antigravity"
	case strings.Contains(low, "codex"):
		return "Codex"
	case strings.Contains(low, "hermes"):
		return "Hermes Agent"
	case strings.Contains(low, "grok"):
		return "Grok"
	default:
		// Capitalize first rune nicely
		r := []rune(strings.TrimSpace(agentID))
		if len(r) > 0 {
			r[0] = unicode.ToUpper(r[0])
		}
		return string(r)
	}
}
