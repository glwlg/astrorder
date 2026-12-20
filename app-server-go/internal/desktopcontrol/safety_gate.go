package desktopcontrol

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// ElementRect describes a UI element's bounding rectangle in screen/window coordinates.
type ElementRect struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

// Center returns the rectangle's center point.
func (r ElementRect) Center() (int, int) {
	return r.X + r.W/2, r.Y + r.H/2
}

// Contains reports whether (px, py) falls inside the rectangle.
func (r ElementRect) Contains(px, py int) bool {
	return r.W > 0 && r.H > 0 && px >= r.X && px <= r.X+r.W && py >= r.Y && py <= r.Y+r.H
}

// ElementRecord holds normalized metadata for one accessibility element captured in a snapshot.
type ElementRecord struct {
	Label      int         `json:"label,omitempty"`
	Token      string      `json:"element_token,omitempty"`
	Role       string      `json:"role,omitempty"`
	Name       string      `json:"name,omitempty"`
	Value      string      `json:"value,omitempty"`
	Bounds     ElementRect `json:"bounds,omitempty"`
	IsPassword bool        `json:"is_password,omitempty"`
}

// SnapshotIndex caches the most recent accessibility snapshot's elements and target window metadata
// so safety gating, password redaction, and semantic target resolution work at microsecond speed.
type SnapshotIndex struct {
	mu          sync.RWMutex
	appName     string
	windowTitle string
	pid         int
	windowID    int
	winBounds   ElementRect
	elements    []ElementRecord
	byLabel     map[int]ElementRecord
	byToken     map[string]ElementRecord
}

func newSnapshotIndex() *SnapshotIndex {
	return &SnapshotIndex{
		byLabel: make(map[int]ElementRecord),
		byToken: make(map[string]ElementRecord),
	}
}

// Update replaces the cached elements from a fresh snapshot CallResult.
func (idx *SnapshotIndex) Update(res *CallResult) {
	if idx == nil || res == nil {
		return
	}
	appName, winTitle, pid, wid, winBounds, elems := extractSnapshotElements(res)
	if len(elems) == 0 && appName == "" && winTitle == "" && pid == 0 {
		return
	}
	byLabel := make(map[int]ElementRecord, len(elems))
	byToken := make(map[string]ElementRecord, len(elems))
	for _, el := range elems {
		if el.Label > 0 {
			byLabel[el.Label] = el
		}
		if el.Token != "" {
			byToken[el.Token] = el
		}
	}
	idx.mu.Lock()
	if appName != "" {
		idx.appName = appName
	}
	if winTitle != "" {
		idx.windowTitle = winTitle
	}
	if pid > 0 {
		idx.pid = pid
	}
	if wid > 0 {
		idx.windowID = wid
	}
	if winBounds.W > 0 && winBounds.H > 0 {
		idx.winBounds = winBounds
	}
	if len(elems) > 0 {
		idx.elements = elems
		idx.byLabel = byLabel
		idx.byToken = byToken
	}
	idx.mu.Unlock()
}

// UpdateWindowContext updates only the active target window name/title (e.g. after app switch/launch).
func (idx *SnapshotIndex) UpdateWindowContext(appName, title string, pid, wid int) {
	if idx == nil {
		return
	}
	idx.mu.Lock()
	if appName != "" {
		idx.appName = appName
	}
	if title != "" {
		idx.windowTitle = title
	}
	if pid > 0 {
		idx.pid = pid
	}
	if wid > 0 {
		idx.windowID = wid
	}
	idx.mu.Unlock()
}

func (idx *SnapshotIndex) Context() (appName, windowTitle string, pid, wid int, bounds ElementRect) {
	if idx == nil {
		return "", "", 0, 0, ElementRect{}
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return idx.appName, idx.windowTitle, idx.pid, idx.windowID, idx.winBounds
}

func (idx *SnapshotIndex) Elements() []ElementRecord {
	if idx == nil {
		return nil
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	out := make([]ElementRecord, len(idx.elements))
	copy(out, idx.elements)
	return out
}

func (idx *SnapshotIndex) FindByLabel(label int) (ElementRecord, bool) {
	if idx == nil || label <= 0 {
		return ElementRecord{}, false
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	el, ok := idx.byLabel[label]
	return el, ok
}

func (idx *SnapshotIndex) FindByToken(token string) (ElementRecord, bool) {
	if idx == nil || strings.TrimSpace(token) == "" {
		return ElementRecord{}, false
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	el, ok := idx.byToken[strings.TrimSpace(token)]
	return el, ok
}

func (idx *SnapshotIndex) FindAtPoint(x, y int) (ElementRecord, bool) {
	if idx == nil {
		return ElementRecord{}, false
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	var best ElementRecord
	bestArea := int(^uint(0) >> 1)
	found := false
	for _, el := range idx.elements {
		if el.Bounds.Contains(x, y) {
			area := el.Bounds.W * el.Bounds.H
			if area < bestArea {
				bestArea = area
				best = el
				found = true
			}
		}
	}
	return best, found
}

const RedactedPasswordValue = "[REDACTED_PASSWORD]"

var passwordRoleKeywords = []string{
	"password",
	"securetext",
	"passcode",
	"密码",
	"口令",
}

func looksLikePasswordElement(role, name string, isPasswordFlag bool) bool {
	if isPasswordFlag {
		return true
	}
	lr := strings.ToLower(strings.TrimSpace(role))
	for _, kw := range passwordRoleKeywords {
		if strings.Contains(lr, kw) {
			return true
		}
	}
	// Only treat name as password field if it is an edit/input role (so buttons named "Forgot Password" aren't hidden).
	if isInputRole(lr) {
		ln := strings.ToLower(strings.TrimSpace(name))
		for _, kw := range []string{"password", "passcode", "passwd", "secret", "api key", "token", "密码", "口令", "验证码"} {
			if strings.Contains(ln, kw) {
				return true
			}
		}
	}
	return false
}

func isInputRole(roleLower string) bool {
	if roleLower == "" {
		return false
	}
	for _, kw := range []string{"edit", "textfield", "textarea", "searchfield", "input", "textbox", "combobox", "field", "password"} {
		if strings.Contains(roleLower, kw) {
			return true
		}
	}
	return false
}

// RedactPasswordFields scrubs any password/secure-field values in both structured Data and
// plain-text UI tree snapshots so secrets never leak to LLM providers or agent transcripts.
func RedactPasswordFields(res *CallResult) int {
	if res == nil {
		return 0
	}
	redacted := 0
	if res.Data != nil {
		redacted += redactPasswordMap(res.Data)
	}
	if res.Text != "" {
		var lineCount int
		res.Text, lineCount = redactPasswordText(res.Text)
		redacted += lineCount
	}
	return redacted
}

func redactPasswordMap(m map[string]any) int {
	if m == nil {
		return 0
	}
	count := 0
	isPwd := false
	for _, k := range []string{"is_password", "isPassword", "IsPassword", "password", "secure"} {
		if raw, ok := m[k]; ok {
			if b, ok := coerceBool(raw); ok && b {
				isPwd = true
			}
		}
	}
	role := firstMapString(m, "role", "control_type", "controlType", "type")
	name := firstMapString(m, "name", "title", "label", "placeholder", "aria_label")
	if looksLikePasswordElement(role, name, isPwd) {
		m["is_password"] = true
		for _, vk := range []string{"value", "text", "current_value", "Value"} {
			if v, ok := m[vk].(string); ok && strings.TrimSpace(v) != "" && v != RedactedPasswordValue {
				m[vk] = RedactedPasswordValue
				count++
			}
		}
	}
	for _, v := range m {
		switch child := v.(type) {
		case map[string]any:
			count += redactPasswordMap(child)
		case []any:
			for _, item := range child {
				if cm, ok := item.(map[string]any); ok {
					count += redactPasswordMap(cm)
				}
			}
		}
	}
	return count
}

var (
	reLineValueEq   = regexp.MustCompile(`(?i)\b(value|text)\s*[:=]\s*("[^"]*"|'[^']*'|[^\s,\]\)]+)`)
	rePasswordHint  = regexp.MustCompile(`(?i)(is_password\s*[:=]\s*true|passwordfield|axsecuretextfield|controltype[:=\s]+password|\[password\]|(?:edit|input|textfield|field)[^\n]{0,40}(?:password|passwd|密码|口令))`)
	reMarkdownElem  = regexp.MustCompile(`(?m)\[([0-9]+)\]\s*([A-Za-z0-9_.-]+)?\s*(?:"([^"]*)"|'([^']*)'|([^\(\[\n]{1,80}))?(?:[^\n]*?\(\s*(-?\d+)\s*,\s*(-?\d+)\s*(?:,\s*(\d+)\s*,\s*(\d+))?\s*\))?`)
	reTokenInLine   = regexp.MustCompile(`(?i)(?:token|element_token)\s*[:=]\s*([A-Za-z0-9_.:-]+)`)
)

func redactPasswordText(text string) (string, int) {
	lines := strings.Split(text, "\n")
	count := 0
	for i, line := range lines {
		if !rePasswordHint.MatchString(line) {
			continue
		}
		replaced := reLineValueEq.ReplaceAllStringFunc(line, func(m string) string {
			idx := strings.IndexAny(m, ":=")
			if idx < 0 {
				return m
			}
			count++
			return m[:idx+1] + `"` + RedactedPasswordValue + `"`
		})
		lines[i] = replaced
	}
	return strings.Join(lines, "\n"), count
}

func extractSnapshotElements(res *CallResult) (appName, winTitle string, pid, wid int, winBounds ElementRect, elems []ElementRecord) {
	if res == nil {
		return
	}
	if res.Data != nil {
		appName = firstMapString(res.Data, "app_name", "app", "application")
		winTitle = firstMapString(res.Data, "window_title", "title")
		if p, ok := coerceInt(res.Data["pid"]); ok {
			pid = p
		}
		if w, ok := coerceInt(res.Data["window_id"]); ok {
			wid = w
		}
		if wb, ok := parseRectAny(res.Data["window_bounds"]); ok {
			winBounds = wb
		}
		collectElementsFromAny(res.Data, &elems)
		// Check nested observation/state wrappers used by cua-driver.
		if obs, ok := res.Data["observation"].(map[string]any); ok {
			if st, ok := obs["state"].(map[string]any); ok {
				if appName == "" {
					appName = firstMapString(st, "app_name", "app")
				}
				if winTitle == "" {
					winTitle = firstMapString(st, "window_title", "title")
				}
				if pid == 0 {
					pid, _ = coerceInt(st["pid"])
				}
				if wid == 0 {
					wid, _ = coerceInt(st["window_id"])
				}
				if winBounds.W == 0 {
					winBounds, _ = parseRectAny(st["window_bounds"])
				}
			}
		}
	}
	if len(elems) == 0 && strings.TrimSpace(res.Text) != "" {
		elems = parseElementsFromText(res.Text)
	}
	return
}

func collectElementsFromAny(v any, out *[]ElementRecord) {
	switch cur := v.(type) {
	case map[string]any:
		// Recognize element-shaped maps.
		tok := firstMapString(cur, "element_token", "token")
		lbl, hasLbl := coerceInt(cur["label"])
		if !hasLbl {
			lbl, hasLbl = coerceInt(cur["id"])
		}
		role := firstMapString(cur, "role", "control_type", "controlType")
		name := firstMapString(cur, "name", "title", "label_text", "placeholder", "aria_label")
		if (hasLbl && lbl > 0) || tok != "" || (role != "" && name != "") {
			bounds, _ := parseRectAny(cur["bounds"])
			if bounds.W == 0 {
				bounds, _ = parseRectAny(cur["rect"])
			}
			if bounds.W == 0 {
				bounds, _ = parseRectAny(cur["bbox"])
			}
			isPwd := false
			for _, pk := range []string{"is_password", "isPassword", "IsPassword"} {
				if b, ok := coerceBool(cur[pk]); ok && b {
					isPwd = true
				}
			}
			isPwd = looksLikePasswordElement(role, name, isPwd)
			val := firstMapString(cur, "value", "text")
			if isPwd {
				val = RedactedPasswordValue
			}
			if lbl > 0 || tok != "" || bounds.W > 0 {
				*out = append(*out, ElementRecord{
					Label:      lbl,
					Token:      tok,
					Role:       role,
					Name:       strings.TrimSpace(name),
					Value:      val,
					Bounds:     bounds,
					IsPassword: isPwd,
				})
			}
		}
		for _, child := range cur {
			switch child.(type) {
			case map[string]any, []any:
				collectElementsFromAny(child, out)
			}
		}
	case []any:
		for _, item := range cur {
			collectElementsFromAny(item, out)
		}
	}
}

func parseElementsFromText(text string) []ElementRecord {
	var out []ElementRecord
	for _, line := range strings.Split(text, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || !strings.Contains(trim, "[") {
			continue
		}
		m := reMarkdownElem.FindStringSubmatch(trim)
		if len(m) == 0 {
			continue
		}
		lbl, err := strconv.Atoi(m[1])
		if err != nil || lbl <= 0 {
			continue
		}
		role := strings.TrimSpace(m[2])
		name := strings.TrimSpace(m[3])
		if name == "" {
			name = strings.TrimSpace(m[4])
		}
		if name == "" {
			name = strings.TrimSpace(m[5])
		}
		var bounds ElementRect
		if m[6] != "" && m[7] != "" {
			x, _ := strconv.Atoi(m[6])
			y, _ := strconv.Atoi(m[7])
			w, _ := strconv.Atoi(m[8])
			h, _ := strconv.Atoi(m[9])
			if w == 0 {
				w = 32
			}
			if h == 0 {
				h = 24
			}
			bounds = ElementRect{X: x, Y: y, W: w, H: h}
		}
		tok := ""
		if tm := reTokenInLine.FindStringSubmatch(trim); len(tm) > 1 {
			tok = strings.TrimSpace(tm[1])
		}
		isPwd := looksLikePasswordElement(role, name, rePasswordHint.MatchString(trim))
		out = append(out, ElementRecord{
			Label:      lbl,
			Token:      tok,
			Role:       role,
			Name:       name,
			Bounds:     bounds,
			IsPassword: isPwd,
		})
	}
	return out
}

func parseRectAny(raw any) (ElementRect, bool) {
	if raw == nil {
		return ElementRect{}, false
	}
	switch v := raw.(type) {
	case ElementRect:
		return v, v.W > 0 && v.H > 0
	case map[string]any:
		x, okX := coerceInt(v["x"])
		y, okY := coerceInt(v["y"])
		w, okW := coerceInt(v["width"])
		if !okW {
			w, okW = coerceInt(v["w"])
		}
		h, okH := coerceInt(v["height"])
		if !okH {
			h, okH = coerceInt(v["h"])
		}
		if !okX {
			x, okX = coerceInt(v["left"])
		}
		if !okY {
			y, okY = coerceInt(v["top"])
		}
		if !okW {
			if r, okR := coerceInt(v["right"]); okR && okX && r > x {
				w, okW = r-x, true
			}
		}
		if !okH {
			if b, okB := coerceInt(v["bottom"]); okB && okY && b > y {
				h, okH = b-y, true
			}
		}
		if okX && okY && okW && okH {
			return ElementRect{X: x, Y: y, W: w, H: h}, w > 0 && h > 0
		}
	case []any:
		if len(v) == 4 {
			a, ok0 := coerceInt(v[0])
			b, ok1 := coerceInt(v[1])
			c, ok2 := coerceInt(v[2])
			d, ok3 := coerceInt(v[3])
			if ok0 && ok1 && ok2 && ok3 {
				return ElementRect{X: a, Y: b, W: c, H: d}, c > 0 && d > 0
			}
		}
	}
	return ElementRect{}, false
}

func firstMapString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// =========================================================================
// DETERMINISTIC HIGH-RISK SAFETY GATE (Deny / Confirm / Allow Fast-Path)
// =========================================================================

// SafetyVerdict is the outcome of EvaluateActionSafety.
type SafetyVerdict struct {
	Decision    string      `json:"decision"` // "allow" | "confirm" | "deny"
	Reason      string      `json:"reason,omitempty"`
	RiskKind    string      `json:"risk_kind,omitempty"`
	ElementName string      `json:"element_name,omitempty"`
	Bounds      ElementRect `json:"bounds,omitempty"`
}

// EventConfirmationRequired is emitted when a high-risk desktop action is paused awaiting user confirmation.
const EventConfirmationRequired = "desktop_control.confirmation_required"

// Linear, non-backtracking patterns for catastrophic shell commands typed into any window.
var hardDenyCommandRegexes = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\brm\s+-[a-z]*r[a-z]*f\b|\brm\s+-[a-z]*f[a-z]*r\b`),
	regexp.MustCompile(`(?i)\b(?:mkfs(?:\.[a-z0-9]+)?|diskpart|bcdedit|vssadmin\s+delete|cipher\s+/w)\b`),
	regexp.MustCompile(`(?i)\bdd\s+if=`),
	regexp.MustCompile(`(?i)\bformat(?:\.com)?\s+[a-z]:`),
	regexp.MustCompile(`(?i)\bremove-item\b[^\n]{0,120}-recurse[^\n]{0,60}-force|\bremove-item\b[^\n]{0,120}-force[^\n]{0,60}-recurse`),
	regexp.MustCompile(`(?i)\b(?:clear-disk|format-volume|remove-partition|stop-computer|restart-computer)\b`),
	regexp.MustCompile(`(?i)\b(?:curl|wget)\b[^\n|]{1,200}\|\s*(?:sh|bash|zsh|fish|pwsh|powershell|python[0-9.]*)\b`),
	regexp.MustCompile(`(?i)\b(?:invoke-expression|iex)\s*\(?\s*(?:irm|iwr|invoke-restmethod|invoke-webrequest)\b`),
	regexp.MustCompile(`(?i)\breg(?:\.exe)?\s+delete\b`),
	regexp.MustCompile(`(?i)\bshutdown(?:\.exe)?\s+/(?:s|r|p)\b`),
}

var (
	highRiskElementPhrasesCN = []string{
		"永久删除", "彻底删除", "清空", "删除", "确认支付", "立即支付", "去支付", "付款", "转账",
		"提交订单", "确认下单", "下单", "发送", "群发", "提交审批", "确认提交", "退出登录",
		"注销", "关机", "重启电脑", "格式化",
	}
	highRiskElementWordsEN = []string{
		"delete", "remove permanently", "erase", "wipe", "purge", "empty trash",
		"pay", "purchase", "checkout", "place order", "confirm order", "transfer",
		"send", "submit", "publish", "post", "sign out", "log out", "shut down", "restart",
	}
	safeBackoutWords = []string{
		"取消", "返回", "暂不", "稍后", "放弃", "关闭预览", "不保存",
		"cancel", "back", "dismiss", "never mind", "undo",
	}
	messagingAppKeywords = []string{
		"wechat", "weixin", "微信", "dingtalk", "钉钉", "feishu", "lark", "飞书",
		"telegram", "slack", "teams", "outlook", "thunderbird", "mail", "qq", "discord", "whatsapp",
	}
	messagingFieldKeywords = []string{
		"消息", "聊天", "回复", "评论", "发送", "私信",
		"message", "reply", "chat", "comment", "compose",
	}
)

func checkHardDenyTypedText(text string) (bool, string) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false, ""
	}
	for _, re := range hardDenyCommandRegexes {
		if m := re.FindString(trimmed); m != "" {
			return true, fmt.Sprintf("检测到高危破坏性命令片段 %q，星序安全层已硬拦截禁止输入", m)
		}
	}
	return false, ""
}

func isHighRiskElementName(name string) (bool, string) {
	clean := strings.TrimSpace(name)
	if clean == "" {
		return false, ""
	}
	lower := strings.ToLower(clean)
	for _, safe := range safeBackoutWords {
		if strings.Contains(lower, safe) {
			return false, ""
		}
	}
	for _, kw := range highRiskElementPhrasesCN {
		if strings.Contains(clean, kw) {
			return true, kw
		}
	}
	for _, kw := range highRiskElementWordsEN {
		if matchesWordOrPhrase(lower, kw) {
			return true, kw
		}
	}
	return false, ""
}

func matchesWordOrPhrase(lowerText, phrase string) bool {
	if strings.Contains(phrase, " ") {
		return strings.Contains(lowerText, phrase)
	}
	idx := 0
	for {
		pos := strings.Index(lowerText[idx:], phrase)
		if pos < 0 {
			return false
		}
		start := idx + pos
		end := start + len(phrase)
		leftOK := start == 0 || !isASCIIAlphaNum(lowerText[start-1])
		rightOK := end == len(lowerText) || !isASCIIAlphaNum(lowerText[end])
		if leftOK && rightOK {
			return true
		}
		idx = start + 1
	}
}

func isASCIIAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
}

func isMessagingWindow(appName, title string) bool {
	hay := strings.ToLower(strings.TrimSpace(appName + " " + title))
	if hay == "" {
		return false
	}
	for _, kw := range messagingAppKeywords {
		if strings.Contains(hay, kw) {
			return true
		}
	}
	return false
}

func isMessagingFieldName(name string) bool {
	hay := strings.ToLower(strings.TrimSpace(name))
	if hay == "" {
		return false
	}
	for _, kw := range messagingFieldKeywords {
		if strings.Contains(hay, kw) {
			return true
		}
	}
	return false
}

// EvaluateActionSafety runs Astrorder's 4-tier deterministic safety gate on mutating desktop actions.
// Safe ordinary actions hit the fast path in microseconds; destructive shell commands are always denied;
// irreversible UI actions (Send/Delete/Pay/Shift+Del/Enter-in-IM/Password) require explicit confirmed=true.
func EvaluateActionSafety(cfg Config, action string, payload map[string]any, snap *SnapshotIndex) SafetyVerdict {
	act := strings.ToLower(strings.TrimSpace(action))
	confirmed := payloadBool(payload, "confirmed", "force_confirm")

	// Resolve active window context for messaging/risk checks.
	appName := payloadString(payload, "app")
	winTitle := payloadString(payload, "window")
	if snap != nil {
		sApp, sTitle, _, _, _ := snap.Context()
		if appName == "" {
			appName = sApp
		}
		if winTitle == "" {
			winTitle = sTitle
		}
	}

	// Tier 1: Hard-deny destructive shell commands in type / multi_edit / steps (cannot be overridden by confirmed).
	switch act {
	case "type":
		text := payloadString(payload, "text")
		if denied, reason := checkHardDenyTypedText(text); denied {
			return SafetyVerdict{Decision: "deny", RiskKind: "dangerous_command", Reason: reason}
		}
	case "multi_edit":
		for _, txt := range extractMultiEditTexts(payload) {
			if denied, reason := checkHardDenyTypedText(txt); denied {
				return SafetyVerdict{Decision: "deny", RiskKind: "dangerous_command", Reason: reason}
			}
		}
	case "steps":
		if steps, err := ValidateBatchSteps(payload["steps"], nil); err == nil {
			for _, st := range steps {
				toolName, args, isCheckOnly, err := inspectBatchStep(st)
				if err != nil || isCheckOnly || args == nil {
					continue
				}
				if toolName == "type_text" || toolName == "set_value" {
					if denied, reason := checkHardDenyTypedText(payloadString(args, "text", "value")); denied {
						return SafetyVerdict{Decision: "deny", RiskKind: "dangerous_command", Reason: reason}
					}
				}
			}
		}
	}

	if !cfg.HighRiskGuard || confirmed {
		return SafetyVerdict{Decision: "allow"}
	}

	// Tier 2: Always-confirm destructive shortcuts (e.g. Shift+Delete permanent file deletion).
	if act == "shortcut" {
		sc := NormalizeShortcut(payloadString(payload, "shortcut", "keys"))
		if sc == "del+shift" {
			return SafetyVerdict{
				Decision: "confirm",
				RiskKind: "destructive_shortcut",
				Reason:   "快捷键 Shift+Delete 会永久删除文件且不可撤销，需用户明确确认后传 confirmed=true 执行",
			}
		}
	}

	// Tier 3: Target element safety floor (password fields & high-risk buttons Send/Delete/Pay/Submit).
	resolvePayloadElement := func(p map[string]any) (ElementRecord, bool) {
		if snap == nil || p == nil {
			return ElementRecord{}, false
		}
		if rawLbl, ok := p["label"]; ok && rawLbl != nil {
			if lbl, ok := coerceInt(rawLbl); ok && lbl > 0 {
				if el, found := snap.FindByLabel(lbl); found {
					return el, true
				}
			}
		}
		if tok := payloadString(p, "element_token"); tok != "" {
			if el, found := snap.FindByToken(tok); found {
				return el, true
			}
		}
		if rawLoc, ok := p["loc"]; ok && rawLoc != nil {
			if pair, err := coerceIntPair(rawLoc); err == nil {
				if el, found := snap.FindAtPoint(pair[0], pair[1]); found {
					return el, true
				}
			}
		}
		return ElementRecord{}, false
	}

	if act == "click" || act == "type" {
		if el, ok := resolvePayloadElement(payload); ok {
			if el.IsPassword {
				return SafetyVerdict{
					Decision:    "confirm",
					RiskKind:    "password_field",
					ElementName: el.Name,
					Bounds:      el.Bounds,
					Reason:      fmt.Sprintf("目标控件「%s」为密码/凭据输入框，为保护隐私需用户确认后方可操作", firstNonEmptyString(el.Name, "密码框")),
				}
			}
			if act == "click" {
				if risky, kw := isHighRiskElementName(el.Name); risky {
					return SafetyVerdict{
						Decision:    "confirm",
						RiskKind:    "high_risk_button",
						ElementName: el.Name,
						Bounds:      el.Bounds,
						Reason:      fmt.Sprintf("目标按钮「%s」命中高危操作词（%s：发送/删除/支付/提交等不可逆操作），需用户确认后传 confirmed=true 执行", el.Name, kw),
					}
				}
			}
		}
		// Also check explicit semantic target string if provided.
		if act == "click" {
			if targetDesc := payloadString(payload, "target"); targetDesc != "" {
				if risky, kw := isHighRiskElementName(targetDesc); risky {
					return SafetyVerdict{
						Decision:    "confirm",
						RiskKind:    "high_risk_button",
						ElementName: targetDesc,
						Reason:      fmt.Sprintf("目标控件「%s」命中高危操作词（%s），需用户确认后传 confirmed=true 执行", targetDesc, kw),
					}
				}
			}
		}
	}

	// Tier 4: Typing newlines or pressing Enter inside messaging / email apps or message inputs.
	if cfg.ConfirmOnNewlineType && act == "type" {
		rawText, _ := payload["text"].(string)
		hasNewline := strings.ContainsAny(rawText, "\r\n")
		pressEnter := payloadBool(payload, "press_enter", "enter")
		if hasNewline || pressEnter {
			el, hasEl := resolvePayloadElement(payload)
			if isMessagingWindow(appName, winTitle) || (hasEl && isMessagingFieldName(el.Name)) {
				return SafetyVerdict{
					Decision:    "confirm",
					RiskKind:    "messaging_send",
					ElementName: firstNonEmptyString(el.Name, appName, winTitle),
					Bounds:      el.Bounds,
					Reason:      fmt.Sprintf("向聊天/邮件窗口（%s）输入包含换行或自动回车的文本可能直接发出消息，需用户确认后传 confirmed=true 执行", firstNonEmptyString(appName, winTitle, el.Name)),
				}
			}
		}
	}

	// Inspect batch steps for high-risk element clicks, Shift+Del, or messaging Enter.
	if act == "steps" {
		if steps, err := ValidateBatchSteps(payload["steps"], nil); err == nil {
			for i, st := range steps {
				toolName, args, isCheckOnly, err := inspectBatchStep(st)
				if err != nil || isCheckOnly || args == nil {
					continue
				}
				if toolName == "hotkey" {
					keys := extractAnyStrings(args["keys"])
					if NormalizeShortcut(strings.Join(keys, "+")) == "del+shift" {
						return SafetyVerdict{
							Decision: "confirm",
							RiskKind: "destructive_shortcut",
							Reason:   fmt.Sprintf("step[%d] 包含永久删除快捷键 Shift+Delete，需用户确认后传 confirmed=true 执行", i),
						}
					}
				}
				if toolName == "click" || toolName == "double_click" {
					if el, ok := resolvePayloadElement(args); ok {
						if el.IsPassword {
							return SafetyVerdict{
								Decision:    "confirm",
								RiskKind:    "password_field",
								ElementName: el.Name,
								Bounds:      el.Bounds,
								Reason:      fmt.Sprintf("step[%d] 命中密码输入框「%s」，需用户确认", i, firstNonEmptyString(el.Name, "密码框")),
							}
						}
						if risky, kw := isHighRiskElementName(el.Name); risky {
							return SafetyVerdict{
								Decision:    "confirm",
								RiskKind:    "high_risk_button",
								ElementName: el.Name,
								Bounds:      el.Bounds,
								Reason:      fmt.Sprintf("step[%d] 点击的高危按钮「%s」命中风险词（%s），需用户确认后传 confirmed=true 执行", i, el.Name, kw),
							}
						}
					}
				}
				if cfg.ConfirmOnNewlineType && (toolName == "type_text" || toolName == "set_value") {
					txt, _ := args["text"].(string)
					if txt == "" {
						txt, _ = args["value"].(string)
					}
					if strings.ContainsAny(txt, "\r\n") && isMessagingWindow(appName, winTitle) {
						return SafetyVerdict{
							Decision: "confirm",
							RiskKind: "messaging_send",
							Reason:   fmt.Sprintf("step[%d] 向聊天/邮件窗口输入含换行文本可能立即发送，需用户确认后传 confirmed=true 执行", i),
						}
					}
				}
			}
		}
	}

	return SafetyVerdict{Decision: "allow"}
}

func extractMultiEditTexts(payload map[string]any) []string {
	var texts []string
	for _, key := range []string{"labels", "locs"} {
		raw, ok := payload[key]
		if !ok || raw == nil {
			continue
		}
		var arr []any
		switch v := raw.(type) {
		case string:
			_ = json.Unmarshal([]byte(v), &arr)
		case []any:
			arr = v
		}
		for _, row := range arr {
			if pair, ok := row.([]any); ok && len(pair) >= 2 {
				if s, ok := pair[len(pair)-1].(string); ok && s != "" {
					texts = append(texts, s)
				}
			}
		}
	}
	return texts
}

func firstNonEmptyString(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
