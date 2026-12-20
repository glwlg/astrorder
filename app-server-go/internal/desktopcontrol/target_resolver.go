package desktopcontrol

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/llmcompat"
)

// ResolvedTarget is the result of two-tier semantic UI element resolution:
// Tier 1 matches the local UIA accessibility tree (zero model cost, <5ms);
// Tier 2 falls back to a multimodal grounding model on a fresh screenshot.
type ResolvedTarget struct {
	Found        bool        `json:"found"`
	X            int         `json:"x"`
	Y            int         `json:"y"`
	Bounds       ElementRect `json:"bounds,omitempty"`
	Label        int         `json:"label,omitempty"`
	ElementToken string      `json:"element_token,omitempty"`
	Role         string      `json:"role,omitempty"`
	Name         string      `json:"name,omitempty"`
	Via          string      `json:"via"` // "uia" | "grounding" | "none"
	Score        float64     `json:"score"`
	LatencyMs    float64     `json:"latency_ms"`
}

var (
	roleSynonyms = map[string][]string{
		"button":   {"button", "btn", "axbutton", "menubutton", "popupbutton", "按钮", "按键"},
		"input":    {"edit", "textfield", "textarea", "searchfield", "input", "textbox", "combobox", "field", "输入框", "文本框", "搜索框", "地址栏", "栏"},
		"link":     {"link", "hyperlink", "axlink", "链接"},
		"checkbox": {"checkbox", "check", "toggle", "switch", "复选框", "勾选框", "开关"},
		"tab":      {"tab", "tabitem", "axtab", "标签页", "页签", "选项卡"},
		"menu":     {"menuitem", "menu", "axmenuitem", "菜单", "菜单项"},
		"list":     {"listitem", "list", "row", "cell", "列表", "列表项", "结果", "条目"},
	}
	ordinalMap = map[string]int{
		"first": 1, "1st": 1, "第一个": 1, "第1个": 1, "第一项": 1, "第一条": 1, "首位": 1,
		"second": 2, "2nd": 2, "第二个": 2, "第2个": 2, "第二项": 2, "第二条": 2,
		"third": 3, "3rd": 3, "第三个": 3, "第3个": 3, "第三项": 3, "第三条": 3,
		"fourth": 4, "4th": 4, "第四个": 4, "第4个": 4,
		"fifth": 5, "5th": 5, "第五个": 5, "第5个": 5,
		"last": -1, "最后一个": -1, "最后一项": -1, "最后一条": -1, "末尾": -1,
	}
	stopWords = map[string]struct{}{
		"the": {}, "a": {}, "an": {}, "on": {}, "in": {}, "of": {}, "to": {}, "at": {}, "for": {},
		"please": {}, "click": {}, "press": {}, "open": {}, "tap": {}, "element": {}, "item": {},
		"点击": {}, "点一下": {}, "按下": {}, "打开": {}, "这个": {}, "那个": {}, "里面": {}, "的": {},
	}
)

// MatchTargetInElements performs fast local zero-model scoring over UIA elements.
func MatchTargetInElements(target string, elements []ElementRecord, threshold float64) (ElementRecord, float64, bool) {
	clean := strings.TrimSpace(target)
	if clean == "" || len(elements) == 0 {
		return ElementRecord{}, 0, false
	}
	if threshold <= 0 {
		threshold = 0.50
	}

	lower := strings.ToLower(clean)
	ordinal := 0
	for k, v := range ordinalMap {
		if strings.Contains(lower, k) {
			ordinal = v
			lower = strings.ReplaceAll(lower, k, " ")
			break
		}
	}

	desiredRoleGroup := ""
	for group, kws := range roleSynonyms {
		for _, kw := range kws {
			if strings.Contains(lower, kw) {
				desiredRoleGroup = group
				// Strip pure role keywords from query tokens so "保存按钮" focuses on "保存".
				if kw == "按钮" || kw == "按键" || kw == "button" || kw == "输入框" || kw == "文本框" || kw == "field" || kw == "input" || kw == "link" || kw == "链接" || kw == "开关" || kw == "标签页" || kw == "tab" {
					lower = strings.ReplaceAll(lower, kw, " ")
				}
				break
			}
		}
		if desiredRoleGroup != "" {
			break
		}
	}

	queryTokens := tokenizeTargetText(lower)

	type scored struct {
		el    ElementRecord
		score float64
		idx   int
	}
	candidates := make([]scored, 0, len(elements))
	for i, el := range elements {
		if el.Bounds.W <= 0 && el.Bounds.H <= 0 && el.Label <= 0 && el.Token == "" {
			continue
		}
		sc := scoreElementCandidate(queryTokens, strings.TrimSpace(lower), desiredRoleGroup, el)
		if sc >= threshold {
			candidates = append(candidates, scored{el: el, score: sc, idx: i})
		}
	}
	if len(candidates) == 0 {
		return ElementRecord{}, 0, false
	}

	if ordinal != 0 {
		// Sort top-to-bottom, left-to-right for natural ordinal selection ("第二个结果").
		sort.SliceStable(candidates, func(i, j int) bool {
			if candidates[i].el.Bounds.Y != candidates[j].el.Bounds.Y {
				return candidates[i].el.Bounds.Y < candidates[j].el.Bounds.Y
			}
			if candidates[i].el.Bounds.X != candidates[j].el.Bounds.X {
				return candidates[i].el.Bounds.X < candidates[j].el.Bounds.X
			}
			return candidates[i].idx < candidates[j].idx
		})
		if ordinal < 0 {
			pick := candidates[len(candidates)-1]
			return pick.el, pick.score, true
		}
		if ordinal-1 < len(candidates) {
			pick := candidates[ordinal-1]
			return pick.el, pick.score, true
		}
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].score != candidates[j].score {
			return candidates[i].score > candidates[j].score
		}
		return candidates[i].idx < candidates[j].idx
	})
	return candidates[0].el, candidates[0].score, true
}

func scoreElementCandidate(queryTokens []string, cleanQuery, desiredRoleGroup string, el ElementRecord) float64 {
	nameLower := strings.ToLower(strings.TrimSpace(el.Name))
	roleLower := strings.ToLower(strings.TrimSpace(el.Role))
	if nameLower == "" && desiredRoleGroup == "" {
		return 0
	}

	var score float64
	if cleanQuery != "" && nameLower == cleanQuery {
		score = 1.0
	} else if cleanQuery != "" && len([]rune(cleanQuery)) >= 2 && strings.Contains(nameLower, cleanQuery) {
		score = 0.88
	} else if len(queryTokens) == 0 {
		if desiredRoleGroup != "" && elementMatchesRoleGroup(roleLower, desiredRoleGroup) {
			score = 0.65
		} else {
			return 0
		}
	} else {
		candTokens := tokenizeTargetText(nameLower)
		hits := 0.0
		for _, qt := range queryTokens {
			if strings.Contains(nameLower, qt) {
				hits += 1.0
				continue
			}
			for _, ct := range candTokens {
				if len(ct) > 2 && (strings.HasPrefix(ct, qt) || strings.HasPrefix(qt, ct)) {
					hits += 0.85
					break
				}
			}
		}
		score = hits / float64(len(queryTokens))
	}

	if desiredRoleGroup != "" {
		if elementMatchesRoleGroup(roleLower, desiredRoleGroup) {
			score += 0.25
		} else {
			score *= 0.6
		}
	}
	if strings.Contains(roleLower, "statictext") || roleLower == "text" {
		score *= 0.85
	}
	if score > 1.0 {
		score = 1.0
	}
	return score
}

func elementMatchesRoleGroup(roleLower, group string) bool {
	if roleLower == "" {
		return false
	}
	for _, kw := range roleSynonyms[group] {
		if strings.Contains(roleLower, kw) {
			return true
		}
	}
	return false
}

func tokenizeTargetText(s string) []string {
	var tokens []string
	var asciiBuf strings.Builder
	flushASCII := func() {
		if asciiBuf.Len() == 0 {
			return
		}
		tok := strings.ToLower(asciiBuf.String())
		asciiBuf.Reset()
		if len(tok) > 3 && strings.HasSuffix(tok, "s") && !strings.HasSuffix(tok, "ss") {
			tok = tok[:len(tok)-1]
		}
		if _, isStop := stopWords[tok]; !isStop && tok != "" {
			tokens = append(tokens, tok)
		}
	}

	var cjkRun []rune
	flushCJK := func() {
		if len(cjkRun) == 0 {
			return
		}
		full := string(cjkRun)
		if _, isStop := stopWords[full]; !isStop {
			tokens = append(tokens, full)
			// Also emit 2-char bigrams for long Chinese phrases so "搜索输入框" matches "搜索".
			if len(cjkRun) >= 3 {
				for i := 0; i < len(cjkRun)-1; i++ {
					bg := string(cjkRun[i : i+2])
					if _, isStop := stopWords[bg]; !isStop {
						tokens = append(tokens, bg)
					}
				}
			}
		}
		cjkRun = cjkRun[:0]
	}

	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			flushCJK()
			asciiBuf.WriteRune(r)
		case unicode.Is(unicode.Han, r):
			flushASCII()
			cjkRun = append(cjkRun, r)
		default:
			flushASCII()
			flushCJK()
		}
	}
	flushASCII()
	flushCJK()
	return tokens
}

var reJSONBrace = regexp.MustCompile(`\{[^{}]*\}`)

// ResolveTarget locates a natural-language UI element ("搜索框", "保存按钮", "second tab")
// via Tier 1 (local UIA tree, 0 model cost) and optional Tier 2 (multimodal vision grounding).
func (s *Service) ResolveTarget(ctx context.Context, payload map[string]any) (ResolvedTarget, error) {
	started := time.Now()
	target := strings.TrimSpace(payloadString(payload, "target", "query", "description"))
	if target == "" {
		return ResolvedTarget{Via: "none"}, fmt.Errorf("%w: find_target requires 'target' description", ErrInvalidInput)
	}

	// 1. Check cached snapshot elements first (unless caller requested refresh or explicit new app).
	refresh := payloadBool(payload, "refresh")
	if !refresh && s.snapIndex != nil && payloadString(payload, "app", "window") == "" {
		if el, score, ok := MatchTargetInElements(target, s.snapIndex.Elements(), 0.55); ok {
			cx, cy := el.Bounds.Center()
			return ResolvedTarget{
				Found:        true,
				X:            cx,
				Y:            cy,
				Bounds:       el.Bounds,
				Label:        el.Label,
				ElementToken: el.Token,
				Role:         el.Role,
				Name:         el.Name,
				Via:          "uia",
				Score:        math.Round(score*1000) / 1000,
				LatencyMs:    float64(time.Since(started).Milliseconds()),
			}, nil
		}
	}

	// 2. Capture fresh UIA snapshot (background-safe, zero focus steal) and retry Tier 1.
	snapPayload := map[string]any{
		"use_ui_tree":       true,
		"use_vision":        false,
		"skip_visual_guard": true,
	}
	for _, k := range []string{"app", "window", "pid", "window_id"} {
		if v, ok := payload[k]; ok && v != nil {
			snapPayload[k] = v
		}
	}
	if s.driver != nil {
		if snapRes, err := s.driver.Invoke(ctx, "snapshot", snapPayload); err == nil && snapRes != nil {
			RedactPasswordFields(snapRes)
			if s.snapIndex != nil {
				s.snapIndex.Update(snapRes)
			}
			if el, score, ok := MatchTargetInElements(target, s.snapIndex.Elements(), 0.50); ok {
				cx, cy := el.Bounds.Center()
				return ResolvedTarget{
					Found:        true,
					X:            cx,
					Y:            cy,
					Bounds:       el.Bounds,
					Label:        el.Label,
					ElementToken: el.Token,
					Role:         el.Role,
					Name:         el.Name,
					Via:          "uia",
					Score:        math.Round(score*1000) / 1000,
					LatencyMs:    float64(time.Since(started).Milliseconds()),
				}, nil
			}
		}
	}

	// 3. Tier 2: Vision grounding fallback via Astrorder's configured multimodal provider (0..1000 grid).
	if s.store != nil && s.driver != nil && !payloadBool(payload, "uia_only") {
		if grounded, ok := s.groundTargetWithVision(ctx, target, payload, started); ok {
			return grounded, nil
		}
	}

	return ResolvedTarget{
		Found:     false,
		Via:       "none",
		LatencyMs: float64(time.Since(started).Milliseconds()),
	}, nil
}

func (s *Service) groundTargetWithVision(ctx context.Context, target string, payload map[string]any, started time.Time) (ResolvedTarget, bool) {
	resolved := aiprovider.ResolveDefault(ctx, s.store)
	if !resolved.IsConfigured() || llmcompat.NormalizeProtocol(resolved.Protocol) == llmcompat.ProtocolAgent {
		return ResolvedTarget{}, false
	}
	shotPayload := map[string]any{
		"skip_visual_guard":   true,
		"max_image_dimension": 1280,
	}
	for _, k := range []string{"app", "window", "pid", "window_id"} {
		if v, ok := payload[k]; ok && v != nil {
			shotPayload[k] = v
		}
	}
	shotRes, err := s.driver.Invoke(ctx, "screenshot", shotPayload)
	if err != nil || shotRes == nil || len(shotRes.Images) == 0 {
		return ResolvedTarget{}, false
	}
	// Apply privacy masks before sending any frame to an external vision model!
	s.applyConfiguredPrivacyMasks(ctx, shotRes, payload)

	img := shotRes.Images[0]
	b64 := strings.TrimSpace(img.DataBase64)
	rawBytes, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(rawBytes) == 0 {
		return ResolvedTarget{}, false
	}
	cfgImg, _, err := image.DecodeConfig(bytes.NewReader(rawBytes))
	if err != nil || cfgImg.Width <= 0 || cfgImg.Height <= 0 {
		return ResolvedTarget{}, false
	}

	gCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	prompt := fmt.Sprintf(
		`Locate the UI element described as: %q on this screenshot.
Reply ONLY with compact JSON: {"found": true, "x": 0..1000, "y": 0..1000, "w": 0..1000, "h": 0..1000, "name": "short label"}
Coordinates are normalized 0..1000 (0,0 top-left; 1000,1000 bottom-right) where (x,y) is the center of the element. If not visible, reply {"found": false}.`,
		target,
	)
	mimeType := firstNonEmptyString(img.MimeType, "image/png")
	content, err := callVisionGrounding(gCtx, s.httpClient, resolved, prompt, mimeType, b64)
	if err != nil {
		return ResolvedTarget{}, false
	}
	jsonBlob := reJSONBrace.FindString(content)
	if jsonBlob == "" {
		return ResolvedTarget{}, false
	}
	var parsed struct {
		Found bool    `json:"found"`
		X     float64 `json:"x"`
		Y     float64 `json:"y"`
		W     float64 `json:"w"`
		H     float64 `json:"h"`
		Name  string  `json:"name"`
	}
	if err := json.Unmarshal([]byte(jsonBlob), &parsed); err != nil || !parsed.Found {
		return ResolvedTarget{}, false
	}
	px := int(math.Round(math.Max(0, math.Min(1000, parsed.X)) / 1000.0 * float64(cfgImg.Width)))
	py := int(math.Round(math.Max(0, math.Min(1000, parsed.Y)) / 1000.0 * float64(cfgImg.Height)))
	pw := int(math.Round(math.Max(0, math.Min(1000, parsed.W)) / 1000.0 * float64(cfgImg.Width)))
	ph := int(math.Round(math.Max(0, math.Min(1000, parsed.H)) / 1000.0 * float64(cfgImg.Height)))
	if pw <= 0 {
		pw = 48
	}
	if ph <= 0 {
		ph = 32
	}
	return ResolvedTarget{
		Found: true,
		X:     px,
		Y:     py,
		Bounds: ElementRect{
			X: maxInt(0, px-pw/2),
			Y: maxInt(0, py-ph/2),
			W: pw,
			H: ph,
		},
		Name:      firstNonEmptyString(parsed.Name, target),
		Via:       "grounding:" + firstNonEmptyString(resolved.Model, resolved.ProviderName),
		Score:     0.8,
		LatencyMs: float64(time.Since(started).Milliseconds()),
	}, true
}

func callVisionGrounding(ctx context.Context, client *http.Client, resolved aiprovider.ResolvedModel, prompt, mimeType, b64 string) (string, error) {
	if client == nil {
		client = http.DefaultClient
	}
	if llmcompat.NormalizeProtocol(resolved.Protocol) == llmcompat.ProtocolGemini {
		base := llmcompat.NormalizeGeminiBaseURL(resolved.BaseURL)
		endpoint := fmt.Sprintf("%s/models/%s:generateContent?key=%s", base, url.PathEscape(strings.TrimPrefix(resolved.Model, "models/")), url.QueryEscape(resolved.APIKey))
		body := map[string]any{
			"contents": []map[string]any{
				{
					"role": "user",
					"parts": []map[string]any{
						{"text": prompt},
						{"inlineData": map[string]any{"mimeType": mimeType, "data": b64}},
					},
				},
			},
			"generationConfig": map[string]any{"maxOutputTokens": 180, "temperature": 0},
		}
		rawBody, _ := json.Marshal(body)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", fmt.Errorf("gemini grounding HTTP %d", resp.StatusCode)
		}
		var parsed struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text string `json:"text"`
					} `json:"parts"`
				} `json:"content"`
			} `json:"candidates"`
		}
		if err := json.Unmarshal(raw, &parsed); err != nil || len(parsed.Candidates) == 0 {
			return "", fmt.Errorf("empty gemini grounding response")
		}
		var out strings.Builder
		for _, p := range parsed.Candidates[0].Content.Parts {
			out.WriteString(p.Text)
		}
		return out.String(), nil
	}

	body := map[string]any{
		"model":      resolved.Model,
		"max_tokens": 180,
		"messages": []map[string]any{
			{
				"role": "user",
				"content": []map[string]any{
					{"type": "text", "text": prompt},
					{"type": "image_url", "image_url": map[string]any{"url": "data:" + mimeType + ";base64," + b64}},
				},
			},
		},
	}
	status, raw, err := llmcompat.PostChatCompletion(ctx, client, resolved.BaseURL, resolved.APIKey, body)
	if err != nil || status < 200 || status >= 300 {
		if err == nil {
			err = fmt.Errorf("vision grounding HTTP %d", status)
		}
		return "", err
	}
	_, text, ok := llmcompat.ExtractMessageText(raw)
	if !ok {
		return "", fmt.Errorf("empty vision grounding content")
	}
	return text, nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
