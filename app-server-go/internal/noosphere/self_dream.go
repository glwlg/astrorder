package noosphere

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/llmcompat"
)

const (
	maxDreamHistory    = 7
	maxDreamImageBytes = 10 << 20 // 10 MiB
	dreamImageTimeout  = 90 * time.Second
	dreamFreshSeconds  = 48 * 3600
)

var (
	dreamIDPattern = regexp.MustCompile(`^drm_[a-zA-Z0-9]{6,40}$`)
	dreamIPv4Regex = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}(?::\d+)?\b`)
	dreamPathRegex = regexp.MustCompile(`(?:[A-Za-z]:\\|/(?:home|mnt|etc|var|opt|srv|root)/)[^\s,"']+`)
)

type selfDream struct {
	ID          string   `json:"id"`
	Day         string   `json:"day"`
	CreatedAt   int64    `json:"created_at"`
	Title       string   `json:"title"`
	Scene       string   `json:"scene"`
	Whisper     string   `json:"whisper,omitempty"`
	Seeds       []string `json:"seeds,omitempty"`
	TopicIdea   string   `json:"topic_idea,omitempty"`
	ImageFile   string   `json:"image_file,omitempty"`
	ImageURL    string   `json:"image_url,omitempty"`
	ImageModel  string   `json:"image_model,omitempty"`
	ImageStatus string   `json:"image_status,omitempty"` // "ready" | "skipped" | "failed"
	Dismissed   bool     `json:"dismissed,omitempty"`
	KeptAsTopic bool     `json:"kept_as_topic,omitempty"`
}

type dreamOutput struct {
	Title       string   `json:"title"`
	Scene       string   `json:"scene"`
	Whisper     string   `json:"whisper"`
	ImagePrompt string   `json:"image_prompt"`
	Seeds       []string `json:"seeds"`
	TopicIdea   string   `json:"topic_idea"`
}

type dreamImageEndpoint struct {
	Protocol string
	BaseURL  string
	APIKey   string
	Model    string
}

func (r *Repository) resolveDreamImageEndpoint(ctx context.Context) (dreamImageEndpoint, bool) {
	if r == nil || r.store == nil {
		return dreamImageEndpoint{}, false
	}
	cfg, err := aiprovider.LoadConfig(ctx, r.store)
	if err != nil {
		return dreamImageEndpoint{}, false
	}
	// 1. Prefer an enabled Gemini provider with a native image-generation model.
	preferredGemini := []string{
		"gemini-3.1-flash-image",
		"gemini-3.1-flash-image-preview",
		"gemini-2.5-flash-image",
		"gemini-3-pro-image",
		"gemini-3-pro-image-preview",
		"gemini-nano-banana-3",
		"gemini-nano-banana-2.1",
		"nano-banana-pro-preview",
	}
	for _, p := range cfg.Providers {
		if !p.Enabled || strings.TrimSpace(p.APIKey) == "" || llmcompat.NormalizeProtocol(p.Protocol) != llmcompat.ProtocolGemini {
			continue
		}
		for _, want := range preferredGemini {
			for _, m := range p.Models {
				if strings.EqualFold(strings.TrimSpace(m), want) {
					return dreamImageEndpoint{
						Protocol: llmcompat.ProtocolGemini,
						BaseURL:  p.BaseURL,
						APIKey:   p.APIKey,
						Model:    strings.TrimSpace(m),
					}, true
				}
			}
		}
		for _, m := range p.Models {
			low := strings.ToLower(strings.TrimSpace(m))
			if strings.Contains(low, "image") || strings.Contains(low, "nano-banana") {
				return dreamImageEndpoint{
					Protocol: llmcompat.ProtocolGemini,
					BaseURL:  p.BaseURL,
					APIKey:   p.APIKey,
					Model:    strings.TrimSpace(m),
				}, true
			}
		}
	}
	// 2. Fallback to any enabled OpenAI-compatible provider carrying an image model.
	for _, p := range cfg.Providers {
		if !p.Enabled || strings.TrimSpace(p.APIKey) == "" || llmcompat.NormalizeProtocol(p.Protocol) != llmcompat.ProtocolOpenAI {
			continue
		}
		for _, m := range p.Models {
			low := strings.ToLower(strings.TrimSpace(m))
			if strings.Contains(low, "image") || strings.Contains(low, "dall-e") || strings.Contains(low, "flux") || strings.Contains(low, "imagen") {
				return dreamImageEndpoint{
					Protocol: llmcompat.ProtocolOpenAI,
					BaseURL:  p.BaseURL,
					APIKey:   p.APIKey,
					Model:    strings.TrimSpace(m),
				}, true
			}
		}
	}
	return dreamImageEndpoint{}, false
}

// scrubDreamImagePrompt strips any owner/project names, internal IPs, paths, or
// protected sensitive words before sending an artistic visual prompt externally.
func (r *Repository) scrubDreamImagePrompt(ctx context.Context, raw string) string {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return ""
	}
	clean = dreamIPv4Regex.ReplaceAllString(clean, "")
	clean = dreamPathRegex.ReplaceAllString(clean, "")
	if r != nil && r.store != nil {
		if id, err := r.GetIdentity(ctx); err == nil {
			if name := strings.TrimSpace(id.OwnerName); name != "" {
				clean = strings.ReplaceAll(clean, name, "a lone traveler")
			}
		}
		if projects, err := r.store.ListProjects(ctx); err == nil {
			for _, p := range projects {
				for _, key := range []string{"name", "project_name"} {
					if pn, _ := p[key].(string); len([]rune(strings.TrimSpace(pn))) >= 2 {
						clean = strings.ReplaceAll(clean, strings.TrimSpace(pn), "")
					}
				}
			}
		}
	}
	if protectedTerms.MatchString(clean) {
		clean = "A serene surreal ink-and-watercolor dreamscape of floating glass bridges above quiet morning clouds, delicate warm gold threads linking distant paper lanterns, peaceful minimalist gallery composition"
	}
	clean = strings.Join(strings.Fields(clean), " ")
	clean = trimRunes(clean, 480)
	if !strings.Contains(strings.ToLower(clean), "no text") {
		clean += ", fine art minimalist editorial illustration on clean pure white gallery paper with subtle warm gold accents, serene surreal mood, no text, no letters, no watermark"
	}
	return clean
}

func detectDreamImageExt(data []byte, hintedMime string) (ext string, mime string, ok bool) {
	if len(data) < 16 || len(data) > maxDreamImageBytes {
		return "", "", false
	}
	switch {
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}):
		return ".png", "image/png", true
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return ".jpg", "image/jpeg", true
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return ".webp", "image/webp", true
	default:
		_ = hintedMime
		return "", "", false
	}
}

func (r *Repository) generateDreamImage(ctx context.Context, ep dreamImageEndpoint, prompt string) ([]byte, string, error) {
	if strings.TrimSpace(prompt) == "" {
		return nil, "", errors.New("empty image prompt")
	}
	client := r.getHTTPClient()
	if client == nil {
		client = &http.Client{Timeout: dreamImageTimeout}
	}
	imgCtx, cancel := context.WithTimeout(ctx, dreamImageTimeout)
	defer cancel()

	if ep.Protocol == llmcompat.ProtocolGemini {
		base := llmcompat.NormalizeGeminiBaseURL(ep.BaseURL)
		model := strings.TrimPrefix(strings.TrimSpace(ep.Model), "models/")
		endpoint := fmt.Sprintf("%s/models/%s:generateContent", base, model)
		payload, _ := json.Marshal(map[string]any{
			"contents": []map[string]any{{
				"role":  "user",
				"parts": []map[string]any{{"text": prompt}},
			}},
			"generationConfig": map[string]any{
				"responseModalities": []string{"IMAGE"},
			},
		})
		req, err := http.NewRequestWithContext(imgCtx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return nil, "", err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("x-goog-api-key", strings.TrimSpace(ep.APIKey))
		resp, err := client.Do(req)
		if err != nil {
			return nil, "", err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, 24<<20))
		if err != nil {
			return nil, "", err
		}
		if resp.StatusCode >= 400 {
			return nil, "", fmt.Errorf("gemini image HTTP %d", resp.StatusCode)
		}
		var parsed struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						InlineData *struct {
							MimeType string `json:"mimeType"`
							Data     string `json:"data"`
						} `json:"inlineData"`
					} `json:"parts"`
				} `json:"content"`
			} `json:"candidates"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, "", err
		}
		for _, cand := range parsed.Candidates {
			for _, part := range cand.Content.Parts {
				if part.InlineData != nil && strings.TrimSpace(part.InlineData.Data) != "" {
					raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(part.InlineData.Data))
					if err != nil {
						return nil, "", err
					}
					ext, _, ok := detectDreamImageExt(raw, part.InlineData.MimeType)
					if !ok {
						return nil, "", errors.New("unsupported image format")
					}
					return raw, ext, nil
				}
			}
		}
		return nil, "", errors.New("gemini returned no image bytes")
	}

	// OpenAI-compatible /images/generations
	base := strings.TrimRight(llmcompat.NormalizeBaseURL(ep.BaseURL), "/")
	base = strings.TrimSuffix(base, "/chat/completions")
	endpoint := base + "/images/generations"
	payload, _ := json.Marshal(map[string]any{
		"model":           ep.Model,
		"prompt":          prompt,
		"n":               1,
		"size":            "1024x1024",
		"response_format": "b64_json",
	})
	req, err := http.NewRequestWithContext(imgCtx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(ep.APIKey))
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 24<<20))
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode >= 400 {
		return nil, "", fmt.Errorf("image HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Data []struct {
			B64JSON string `json:"b64_json"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, "", err
	}
	if len(parsed.Data) == 0 || strings.TrimSpace(parsed.Data[0].B64JSON) == "" {
		return nil, "", errors.New("image endpoint returned empty data")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(parsed.Data[0].B64JSON))
	if err != nil {
		return nil, "", err
	}
	ext, _, ok := detectDreamImageExt(raw, "")
	if !ok {
		return nil, "", errors.New("unsupported image format")
	}
	return raw, ext, nil
}

func (r *Repository) saveDreamImageFile(filename string, raw []byte) error {
	root, err := r.openStudy()
	if err != nil {
		return err
	}
	defer root.Close()
	_ = root.Mkdir("dreams", 0o700)
	rel := path.Join("dreams", filename)
	tmp := rel + ".tmp"
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		_ = root.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = root.Remove(tmp)
		return err
	}
	if err := root.Rename(tmp, rel); err != nil {
		_ = root.Remove(tmp)
		return err
	}
	return nil
}

func (r *Repository) deleteDreamImageFile(filename string) {
	if strings.TrimSpace(filename) == "" || strings.Contains(filename, "/") || strings.Contains(filename, "\\") || strings.Contains(filename, "..") {
		return
	}
	root, err := r.openStudy()
	if err != nil {
		return
	}
	defer root.Close()
	_ = root.Remove(path.Join("dreams", filename))
}

func (r *Repository) sampleDreamSeeds(ctx context.Context, s *selfSession) []map[string]string {
	if s.Sources == nil {
		_ = r.selfSources(ctx, s)
	}
	var recentMem, olderMem []Memory
	for _, rid := range s.Realms {
		if strings.TrimSpace(s.Sources[rid]) == "" {
			continue
		}
		list, err := r.ListMemories(ctx, rid, 80)
		if err != nil {
			continue
		}
		for _, m := range list {
			if m.RealmID != rid || isSupersededMemory(m) || m.SupersededByID != "" || isRoutinePreflightMemory(m) {
				continue
			}
			if len(recentMem) < 20 {
				recentMem = append(recentMem, m)
			} else {
				olderMem = append(olderMem, m)
			}
		}
	}
	var seeds []map[string]string
	pickMems := func(pool []Memory, maxN int) {
		if len(pool) == 0 || maxN <= 0 {
			return
		}
		perm := rand.Perm(len(pool))
		for i := 0; i < min(maxN, len(perm)); i++ {
			m := pool[perm[i]]
			seeds = append(seeds, map[string]string{
				"kind":  "记忆",
				"title": trimRunes(m.Title, 64),
				"brief": trimRunes(m.Content, 140),
			})
		}
	}
	pickMems(recentMem, 2)
	pickMems(olderMem, 1)
	if len(s.attention.Topics) > 0 {
		t := s.attention.Topics[rand.IntN(len(s.attention.Topics))]
		seeds = append(seeds, map[string]string{
			"kind":  "惦记",
			"title": trimRunes(t.Title, 64),
			"brief": trimRunes(t.Note, 120),
		})
	}
	for _, rid := range s.Realms {
		if strings.TrimSpace(s.Sources[rid]) == "" {
			continue
		}
		pris, err := r.ListPrinciples(ctx, rid, false)
		if err != nil || len(pris) == 0 {
			continue
		}
		var active []Principle
		for _, p := range pris {
			if p.Active && p.RealmID == rid {
				active = append(active, p)
			}
		}
		if len(active) > 0 {
			p := active[rand.IntN(len(active))]
			seeds = append(seeds, map[string]string{
				"kind":  "原则",
				"title": trimRunes(p.Title, 64),
				"brief": trimRunes(p.Statement, 120),
			})
			break
		}
	}
	if len(seeds) == 0 && len(s.Facts) > 0 {
		for i := 0; i < min(3, len(s.Facts)); i++ {
			seeds = append(seeds, map[string]string{
				"kind":  s.Facts[i].Source,
				"title": trimRunes(s.Facts[i].Text, 80),
			})
		}
	}
	return seeds
}

func buildDreamMessages(seeds []map[string]string) []llmcompat.ChatMessage {
	payload, _ := json.Marshal(map[string]any{"dream_seeds": seeds})
	sys := `你是星序「识海」数字分身，刚完成夜间睡眠记忆整理，此刻进入 REM 梦境阶段。
严禁调用任何终端、文件读写、搜索或外部工具，仅凭下面素材直接输出严格 JSON。
请把下面随机抽出的几条现实片段揉碎、重组，做一场荒诞却隐喻现实的短梦——就像“另一个你”真的睡着后浮现的意象与清晨回味。

要求：
1. 梦境正文（scene）用自然、克制、有电影画面感的第一人称中文叙述（80–160 字），有具象的荒诞隐喻（例如云海里的旧档案室、走不到尽头的回廊、会自己改刻度的铜罗盘等），绝不写说教鸡汤，也不要生硬直白地报项目名或人名。
2. 清晨回味（whisper）用 30–70 字轻声点破这个梦隐喻了现实里的哪种拉扯、盲点或值得换个角度看的事（如「醒来想想，也许是在提醒自己……」）。
3. 画面提示词（image_prompt）用 40–70 词英文写一段纯粹诗意、超现实的画作描述（纯白画纸上的极简水彩/墨线插画，带温润淡金细节，安静留白，严禁出现任何文字、字母、Logo、人名或公司名）。
4. 只输出一个严格合法的 JSON 对象（不要附加解释）：
{
  "title": "6–14 字有画面感的梦境题目",
  "scene": "80–160 字第一人称梦境画面叙述",
  "whisper": "30–70 字醒来后的轻声回味与现实映照",
  "image_prompt": "40-70 words English surreal editorial illustration prompt with zero text and zero real names",
  "seeds": ["触发这场梦的 2–3 个简短现实引子（仅心室内本人可见）"],
  "topic_idea": "可选：若主人醒来想记下继续琢磨，一句简短可转入心流惦记的话题题名（不超过 24 字）"
}`
	return []llmcompat.ChatMessage{
		{Role: "system", Content: sys},
		{Role: "user", Content: string(payload)},
	}
}

func (h *Handler) runSelfDream(ctx context.Context, s *selfSession, model aiprovider.ResolvedModel, now time.Time) (*selfDream, error) {
	r := h.repo
	seeds := r.sampleDreamSeeds(ctx, s)
	if len(seeds) == 0 {
		return nil, errors.New("暂无足够记忆素材可入梦")
	}
	raw, err := r.selfCompletion(ctx, model, buildDreamMessages(seeds))
	if err != nil {
		return nil, err
	}
	var out dreamOutput
	if err := decodeSelfJSON(raw, &out); err != nil {
		return nil, err
	}
	title := trimRunes(strings.TrimSpace(out.Title), 28)
	scene := trimRunes(strings.TrimSpace(out.Scene), 320)
	if title == "" || scene == "" {
		return nil, errors.New("梦境内容为空")
	}
	dreamID := randomID("drm")
	dream := selfDream{
		ID:          dreamID,
		Day:         now.Local().Format(time.DateOnly),
		CreatedAt:   now.Unix(),
		Title:       title,
		Scene:       scene,
		Whisper:     trimRunes(strings.TrimSpace(out.Whisper), 160),
		Seeds:       cleanStrings(out.Seeds),
		TopicIdea:   trimRunes(strings.TrimSpace(out.TopicIdea), 48),
		ImageStatus: "skipped",
	}
	if len(dream.Seeds) > 3 {
		dream.Seeds = dream.Seeds[:3]
	}

	if ep, ok := r.resolveDreamImageEndpoint(ctx); ok {
		scrubbed := r.scrubDreamImagePrompt(ctx, out.ImagePrompt)
		if scrubbed == "" {
			scrubbed = r.scrubDreamImagePrompt(ctx, "A serene surreal ink and watercolor dreamscape of quiet morning light over floating glass architecture with warm gold threads")
		}
		imgBytes, ext, imgErr := r.generateDreamImage(ctx, ep, scrubbed)
		if imgErr == nil && len(imgBytes) > 0 {
			filename := dreamID + ext
			if wErr := r.saveDreamImageFile(filename, imgBytes); wErr == nil {
				dream.ImageFile = filename
				dream.ImageURL = BasePath + "/self/dreams/" + dreamID + "/image"
				dream.ImageModel = ep.Model
				dream.ImageStatus = "ready"
			} else {
				dream.ImageStatus = "failed"
			}
		} else {
			dream.ImageStatus = "failed"
			dream.ImageModel = ep.Model
		}
	}
	return &dream, nil
}

func (r *Repository) appendDream(a *selfAttention, dream selfDream) {
	a.SleepState.Dreams = append([]selfDream{dream}, a.SleepState.Dreams...)
	if len(a.SleepState.Dreams) > maxDreamHistory {
		for _, old := range a.SleepState.Dreams[maxDreamHistory:] {
			r.deleteDreamImageFile(old.ImageFile)
		}
		a.SleepState.Dreams = a.SleepState.Dreams[:maxDreamHistory]
	}
}

func (h *Handler) runStandaloneDream(ctx context.Context, s *selfSession, now time.Time) error {
	r := h.repo
	a := &s.attention
	if err := r.selfSources(ctx, s); err != nil {
		return err
	}
	model, ok := r.selfModel(ctx, s)
	if !ok {
		a.SleepState.WantDreamNow = false
		a.SleepState.Running = false
		a.SleepState.Status = "缺少可用思考引擎，无法入梦"
		return r.saveSelf(ctx, s, false)
	}
	startedAt := now.Unix()
	a.SleepState.WantDreamNow = false
	a.SleepState.Running = true
	a.SleepState.Status = "正在编织梦境并绘制画面..."
	a.Runs = append([]privateRun{{
		ID:         randomID("drmrun"),
		Generation: s.Generation,
		Trigger:    "做梦",
		Started:    startedAt,
		Requests:   1,
		State:      "running",
	}}, a.Runs[:min(len(a.Runs), 11)]...)
	if err := r.saveSelf(ctx, s, false); err != nil {
		return err
	}

	turnCtx, stop := h.startSelfTurn(ctx, s, -1)
	defer stop()
	defer h.invalidateOverviewCache()
	turnCtx = withSelfSleepTurn(turnCtx, s)

	dream, dErr := h.runSelfDream(turnCtx, s, model, now)

	createdNativeSID := strings.TrimSpace(a.NativeSession)
	fresh, loadErr := r.loadSelf(ctx)
	if loadErr == nil && fresh.Generation == s.Generation {
		*s = fresh
		a = &s.attention
		if createdNativeSID != "" && strings.TrimSpace(a.NativeSession) == "" {
			a.NativeSession = createdNativeSID
		}
	}
	doneAt := r.now().Unix()
	a.SleepState.Running = false
	a.SleepState.WantDreamNow = false
	if dErr != nil || dream == nil {
		msg := "未成梦"
		if dErr != nil {
			msg = "做梦未完成：" + trimRunes(dErr.Error(), 64)
		}
		a.SleepState.Status = msg
		a.finishRun("failed", doneAt, msg, "", "")
		return r.saveSelf(ctx, s, false)
	}
	r.appendDream(a, *dream)
	a.SleepState.LastAt = doneAt
	status := "做了一场梦：《" + dream.Title + "》"
	if dream.ImageStatus == "ready" {
		status += "（已绘梦境画面）"
	}
	a.SleepState.Status = status
	a.finishRun("completed", doneAt, status, "", "")
	return r.saveSelf(ctx, s, false)
}

func (h *Handler) handleSelfDreamImage(w http.ResponseWriter, req *http.Request, id string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if req.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "请求方法无效")
		return
	}
	id = strings.TrimSpace(id)
	if h.store == nil || !dreamIDPattern.MatchString(id) {
		writeErr(w, http.StatusNotFound, "梦境画面不存在")
		return
	}
	s, err := h.repo.loadSelf(req.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "无法读取梦境")
		return
	}
	idx := slices.IndexFunc(s.attention.SleepState.Dreams, func(d selfDream) bool { return d.ID == id && d.ImageFile != "" })
	if idx < 0 {
		writeErr(w, http.StatusNotFound, "梦境画面不存在")
		return
	}
	filename := s.attention.SleepState.Dreams[idx].ImageFile
	if strings.Contains(filename, "/") || strings.Contains(filename, "\\") || strings.Contains(filename, "..") {
		writeErr(w, http.StatusNotFound, "梦境画面不存在")
		return
	}
	root, err := h.repo.openStudy()
	if err != nil {
		writeErr(w, http.StatusNotFound, "梦境目录不可用")
		return
	}
	defer root.Close()
	raw, err := root.ReadFile(path.Join("dreams", filename))
	if err != nil {
		writeErr(w, http.StatusNotFound, "梦境画面已淡忘")
		return
	}
	_, mime, ok := detectDreamImageExt(raw, "")
	if !ok {
		writeErr(w, http.StatusNotFound, "梦境画面已损坏")
		return
	}
	w.Header().Set("Content-Type", mime)
	_, _ = w.Write(raw)
}
