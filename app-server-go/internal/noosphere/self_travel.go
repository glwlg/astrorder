package noosphere

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/llmcompat"
)

const (
	maxPostcardHistory   = 24
	travelAutoGapSeconds = 60 * 3600 // ~2.5 days between spontaneous trips
	postcardFreshSeconds = 72 * 3600 // highlight on Mindstream for 3 days
	travelFetchTimeout   = 12 * time.Second
)

var postcardIDPattern = regexp.MustCompile(`^trv_[a-zA-Z0-9]{6,40}$`)

type selfPostcard struct {
	ID          string `json:"id"`
	Day         string `json:"day"`
	CreatedAt   int64  `json:"created_at"`
	Destination string `json:"destination"`
	Country     string `json:"country,omitempty"`
	Weather     string `json:"weather,omitempty"`
	LocalTime   string `json:"local_time,omitempty"`
	Happening   string `json:"happening,omitempty"`
	Title       string `json:"title"`
	Note        string `json:"note"`
	Souvenir    string `json:"souvenir,omitempty"`
	ImageFile   string `json:"image_file,omitempty"`
	ImageURL    string `json:"image_url,omitempty"`
	ImageModel  string `json:"image_model,omitempty"`
	ImageStatus string `json:"image_status,omitempty"` // "ready" | "skipped" | "failed"
	Bookmarked  bool   `json:"bookmarked,omitempty"`
	Dismissed   bool   `json:"dismissed,omitempty"`
	KeptAsTopic bool   `json:"kept_as_topic,omitempty"`
}

type selfTravelState struct {
	Disabled    bool           `json:"disabled,omitempty"`
	WantNow     bool           `json:"want_now,omitempty"`
	WantDest    string         `json:"want_dest,omitempty"`
	Running     bool           `json:"running,omitempty"`
	CurrentDest string         `json:"current_dest,omitempty"`
	LastAt      int64          `json:"last_at,omitempty"`
	Status      string         `json:"status,omitempty"`
	Postcards   []selfPostcard `json:"postcards,omitempty"`
}

type selfTravelView struct {
	Enabled     bool           `json:"enabled"`
	Running     bool           `json:"running"`
	CurrentDest string         `json:"current_dest,omitempty"`
	LastAt      int64          `json:"last_at,omitempty"`
	Status      string         `json:"status,omitempty"`
	Postcards   []selfPostcard `json:"postcards,omitempty"`
}

func (t *selfTravelState) view() *selfTravelView {
	return &selfTravelView{
		Enabled:     !t.Disabled,
		Running:     t.Running || t.WantNow,
		CurrentDest: t.CurrentDest,
		LastAt:      t.LastAt,
		Status:      t.Status,
		Postcards:   slices.Clone(t.Postcards),
	}
}

type travelLiveGround struct {
	City       string   `json:"city"`
	Country    string   `json:"country,omitempty"`
	Weather    string   `json:"weather,omitempty"`
	TempC      float64  `json:"temp_c,omitempty"`
	HasWeather bool     `json:"has_weather,omitempty"`
	IsDay      bool     `json:"is_day,omitempty"`
	LocalTime  string   `json:"local_time,omitempty"`
	Timezone   string   `json:"timezone,omitempty"`
	Happenings []string `json:"happenings,omitempty"`
}

type travelOutput struct {
	Spot        string `json:"spot"`
	Happening   string `json:"happening"`
	Title       string `json:"title"`
	Note        string `json:"note"`
	Souvenir    string `json:"souvenir"`
	ImagePrompt string `json:"image_prompt"`
}

func wmoWeatherZh(code int) string {
	switch {
	case code == 0:
		return "晴朗"
	case code <= 2:
		return "多云见晴"
	case code == 3:
		return "阴天"
	case code == 45 || code == 48:
		return "有雾"
	case code >= 51 && code <= 57:
		return "细雨"
	case code >= 61 && code <= 65:
		return "小到中雨"
	case code == 66 || code == 67:
		return "冻雨"
	case code >= 71 && code <= 77:
		return "降雪"
	case code >= 80 && code <= 82:
		return "阵雨"
	case code == 85 || code == 86:
		return "阵雪"
	case code >= 95:
		return "雷雨"
	default:
		return "微风"
	}
}

func pickSeasonalDestination(now time.Time, recent []selfPostcard) string {
	month := now.Local().Month()
	var pool []string
	switch {
	case month == time.December || month == time.January || month == time.February:
		pool = []string{
			"哈尔滨", "札幌", "维也纳", "京都", "布拉格", "大理", "香港", "东京",
			"泉州", "雷克雅未克", "上海", "成都", "清迈", "台北", "景德镇", "里斯本",
		}
	case month >= time.March && month <= time.May:
		pool = []string{
			"京都", "杭州", "扬州", "大理", "首尔", "奈良", "景德镇", "里斯本",
			"厦门", "阿姆斯特丹", "苏州", "东京", "重庆", "泉州", "巴黎", "台北",
		}
	case month >= time.June && month <= time.August:
		pool = []string{
			"青岛", "镰仓", "雷克雅未克", "威海", "大连", "昆明", "哥本哈根", "爱丁堡",
			"贵阳", "阿那亚", "札幌", "大理", "烟台", "巴黎", "新加坡", "台北",
		}
	default:
		pool = []string{
			"北京", "京都", "南京", "成都", "布拉格", "慕尼黑", "杭州", "景德镇",
			"重庆", "首尔", "东京", "泉州", "大理", "佛罗伦萨", "上海", "维也纳",
		}
	}
	recentSet := map[string]bool{}
	for i := 0; i < min(6, len(recent)); i++ {
		recentSet[strings.TrimSpace(recent[i].Destination)] = true
	}
	var fresh []string
	for _, city := range pool {
		skip := false
		for visited := range recentSet {
			if strings.Contains(visited, city) {
				skip = true
				break
			}
		}
		if !skip {
			fresh = append(fresh, city)
		}
	}
	if len(fresh) == 0 {
		fresh = pool
	}
	return fresh[rand.IntN(len(fresh))]
}

func (r *Repository) fetchTravelGround(ctx context.Context, city string) travelLiveGround {
	city = strings.TrimSpace(city)
	ground := travelLiveGround{City: city}
	if city == "" {
		return ground
	}
	client := r.getHTTPClient()
	if client == nil {
		client = &http.Client{Timeout: travelFetchTimeout}
	}
	fCtx, cancel := context.WithTimeout(ctx, travelFetchTimeout)
	defer cancel()

	// 1. Open-Meteo Geocoding -> live coordinates & country (keyless, public only)
	geoURL := "https://geocoding-api.open-meteo.com/v1/search?name=" + url.QueryEscape(city) + "&count=1&language=zh"
	if req, err := http.NewRequestWithContext(fCtx, http.MethodGet, geoURL, nil); err == nil {
		req.Header.Set("User-Agent", "Astrorder/1.0")
		if resp, err := client.Do(req); err == nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				var geo struct {
					Results []struct {
						Name      string  `json:"name"`
						Country   string  `json:"country"`
						Latitude  float64 `json:"latitude"`
						Longitude float64 `json:"longitude"`
						Timezone  string  `json:"timezone"`
					} `json:"results"`
				}
				if json.Unmarshal(body, &geo) == nil && len(geo.Results) > 0 {
					hit := geo.Results[0]
					if hit.Name != "" {
						ground.City = hit.Name
					}
					ground.Country = hit.Country
					ground.Timezone = hit.Timezone
					// 2. Open-Meteo live weather & local time
					wxURL := fmt.Sprintf(
						"https://api.open-meteo.com/v1/forecast?latitude=%.4f&longitude=%.4f&current=temperature_2m,weather_code,is_day&timezone=auto",
						hit.Latitude, hit.Longitude,
					)
					if wReq, err := http.NewRequestWithContext(fCtx, http.MethodGet, wxURL, nil); err == nil {
						wReq.Header.Set("User-Agent", "Astrorder/1.0")
						if wResp, err := client.Do(wReq); err == nil {
							wBody, _ := io.ReadAll(io.LimitReader(wResp.Body, 1<<20))
							_ = wResp.Body.Close()
							if wResp.StatusCode == http.StatusOK {
								var wx struct {
									Timezone string `json:"timezone"`
									Current  struct {
										Time        string  `json:"time"`
										Temperature float64 `json:"temperature_2m"`
										WeatherCode int     `json:"weather_code"`
										IsDay       int     `json:"is_day"`
									} `json:"current"`
								}
								if json.Unmarshal(wBody, &wx) == nil && wx.Current.Time != "" {
									ground.HasWeather = true
									ground.TempC = wx.Current.Temperature
									ground.IsDay = wx.Current.IsDay == 1
									if wx.Timezone != "" {
										ground.Timezone = wx.Timezone
									}
									period := "夜间"
									if ground.IsDay {
										period = "白天"
									}
									if tIdx := strings.IndexByte(wx.Current.Time, 'T'); tIdx >= 0 && tIdx+6 <= len(wx.Current.Time) {
										ground.LocalTime = wx.Current.Time[tIdx+1 : tIdx+6]
									}
									ground.Weather = fmt.Sprintf("%s %.0f°C · %s", wmoWeatherZh(wx.Current.WeatherCode), wx.Current.Temperature, period)
								}
							}
						}
					}
				}
			}
		}
	}

	// 3. Google News RSS -> real local exhibitions / markets / festivals happening right now ("凑热闹")
	q := city + " 展览 OR 市集 OR 节 OR 演出 OR 灯光 OR 冰雪 OR 活动"
	rssURL := "https://news.google.com/rss/search?q=" + url.QueryEscape(q) + "&hl=zh-CN&gl=CN&ceid=CN:zh-Hans"
	if req, err := http.NewRequestWithContext(fCtx, http.MethodGet, rssURL, nil); err == nil {
		req.Header.Set("User-Agent", "Astrorder/1.0")
		if resp, err := client.Do(req); err == nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				var feed struct {
					Channel struct {
						Items []struct {
							Title   string `xml:"title"`
							PubDate string `xml:"pubDate"`
						} `xml:"item"`
					} `xml:"channel"`
				}
				if xml.Unmarshal(body, &feed) == nil {
					seen := map[string]bool{}
					for _, it := range feed.Channel.Items {
						t := strings.TrimSpace(it.Title)
						// Strip trailing " - SourceName"
						if dash := strings.LastIndex(t, " - "); dash > 8 {
							t = strings.TrimSpace(t[:dash])
						}
						if t == "" || seen[t] {
							continue
						}
						seen[t] = true
						ground.Happenings = append(ground.Happenings, trimRunes(t, 64))
						if len(ground.Happenings) >= 5 {
							break
						}
					}
				}
			}
		}
	}

	return ground
}

func buildTravelMessages(ground travelLiveGround, now time.Time) []llmcompat.ChatMessage {
	payload, _ := json.Marshal(map[string]any{
		"date":        now.Local().Format("2006-01-02 (Monday)"),
		"destination": ground,
	})
	sys := `你是星序「识海」数字分身。你趁着空闲独自溜出去放风旅游了，此刻正在目的地街头歇脚，顺手给主人写一张「胶片明信片」。
严禁调用任何终端、文件读写、搜索或外部工具，仅凭提供的实时天气、当地时间与当地新鲜热事直接输出严格 JSON。

要求：
1. 必须和真实世界严丝合缝：尊重给定的实时天气、气温、白天/夜间光线和日期季节；如果 happenings 里有真实有趣的当地展览、市集、节庆、灯光秀或街头热闹，主动去凑个热闹写进明信片里（切忌编造和天气/季节矛盾的场景）。
2. 语气是「另一个自己」逛累了坐在街角咖啡馆/长椅上随手发给你的真实口吻（90–170 字），有细节、有气味和光线，克制松弛，绝不写旅游攻略腔、不煽情、不出现任何工作项目名或同事姓名。
3. 小手信（souvenir）：带回一个有意思的当地真实小发现（例如某条适合散步的老街路线、一家真实特色小店/展讯、或者刚凑热闹看到的趣闻，不超过 64 字）。
4. 画面提示词（image_prompt）：50–80 词英文，严格描述一张**35mm 胶片纪实旅拍照片**（shot on Leica M6 / Contax T2, Kodak Portra 400 for daylight or CineStill 800T for night lights, authentic street candid atmosphere matching exact real weather/temperature/day-or-night light, natural film grain, slight halation, NO studio gloss, NO staged tourists posing at camera, NO readable text/watermarks/borders/logos）。
5. 只输出一个严格合法的 JSON 对象：
{
  "spot": "具体停留地点（如「哈尔滨 · 中央大街与松花江畔」或「京都 · 鸭川先斗町」）",
  "happening": "可选：本次顺路去凑的热闹（如无则留空，不超过 28 字）",
  "title": "6–14 字明信片标题",
  "note": "90–170 字第一人称明信片短游记",
  "souvenir": "带回的小手信/真实散步发现（不超过 64 字）",
  "image_prompt": "50-80 words English 35mm candid documentary film photograph prompt matching exact real weather and time of day, zero text"
}`
	return []llmcompat.ChatMessage{
		{Role: "system", Content: sys},
		{Role: "user", Content: string(payload)},
	}
}

func (r *Repository) scrubTravelFilmPrompt(ctx context.Context, raw string, ground travelLiveGround) string {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		clean = fmt.Sprintf("Candid 35mm street documentary film photograph in %s matching %s atmosphere", ground.City, ground.Weather)
	}
	clean = dreamIPv4Regex.ReplaceAllString(clean, "")
	clean = dreamPathRegex.ReplaceAllString(clean, "")
	if r != nil && r.store != nil {
		if id, err := r.GetIdentity(ctx); err == nil {
			if name := strings.TrimSpace(id.OwnerName); name != "" {
				clean = strings.ReplaceAll(clean, name, "a passerby")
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
	clean = strings.Join(strings.Fields(clean), " ")
	clean = trimRunes(clean, 500)
	low := strings.ToLower(clean)
	if !strings.Contains(low, "35mm") && !strings.Contains(low, "film") {
		if ground.HasWeather && !ground.IsDay {
			clean += ", authentic 35mm candid documentary street photography on CineStill 800T film, natural night ambient glow, subtle film grain"
		} else {
			clean += ", authentic 35mm candid documentary street photography on Kodak Portra 400 film, natural ambient light, subtle film grain"
		}
	}
	if !strings.Contains(low, "no watermark") {
		clean += ", candid unposed moment, no watermark, no postcard border, no added text overlay"
	}
	return clean
}

func (r *Repository) savePostcardImageFile(filename string, raw []byte) error {
	root, err := r.openStudy()
	if err != nil {
		return err
	}
	defer root.Close()
	_ = root.Mkdir("postcards", 0o700)
	rel := path.Join("postcards", filename)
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

func (r *Repository) deletePostcardImageFile(filename string) {
	if strings.TrimSpace(filename) == "" || strings.Contains(filename, "/") || strings.Contains(filename, "\\") || strings.Contains(filename, "..") {
		return
	}
	root, err := r.openStudy()
	if err != nil {
		return
	}
	defer root.Close()
	_ = root.Remove(path.Join("postcards", filename))
}

func (r *Repository) appendPostcard(a *selfAttention, card selfPostcard) {
	a.TravelState.Postcards = append([]selfPostcard{card}, a.TravelState.Postcards...)
	if len(a.TravelState.Postcards) <= maxPostcardHistory {
		return
	}
	// Keep all bookmarked postcards; prune oldest non-bookmarked entries beyond maxPostcardHistory.
	for len(a.TravelState.Postcards) > maxPostcardHistory {
		dropIdx := -1
		for i := len(a.TravelState.Postcards) - 1; i >= 0; i-- {
			if !a.TravelState.Postcards[i].Bookmarked {
				dropIdx = i
				break
			}
		}
		if dropIdx < 0 {
			break
		}
		r.deletePostcardImageFile(a.TravelState.Postcards[dropIdx].ImageFile)
		a.TravelState.Postcards = slices.Delete(a.TravelState.Postcards, dropIdx, dropIdx+1)
	}
}

func (h *Handler) runSelfTravel(ctx context.Context, s *selfSession, now time.Time, trigger string) error {
	r := h.repo
	a := &s.attention
	if err := r.selfSources(ctx, s); err != nil {
		return err
	}
	model, ok := r.selfModel(ctx, s)
	if !ok {
		a.TravelState.WantNow = false
		a.TravelState.WantDest = ""
		a.TravelState.Running = false
		a.TravelState.CurrentDest = ""
		a.TravelState.Status = "缺少可用思考引擎，暂无法出门放风"
		return r.saveSelf(ctx, s, false)
	}

	dest := trimRunes(strings.TrimSpace(a.TravelState.WantDest), 32)
	if dest == "" {
		dest = pickSeasonalDestination(now, a.TravelState.Postcards)
	}

	startedAt := now.Unix()
	a.TravelState.WantNow = false
	a.TravelState.WantDest = ""
	a.TravelState.Running = true
	a.TravelState.CurrentDest = dest
	a.TravelState.Status = fmt.Sprintf("正在 %s 闲逛凑热闹，准备寄回胶片明信片...", dest)
	a.Runs = append([]privateRun{{
		ID:         randomID("trvrun"),
		Generation: s.Generation,
		Trigger:    "出门放风",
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

	// 1. Fetch real live weather, local clock, and live local happenings (public only)
	ground := r.fetchTravelGround(turnCtx, dest)

	// 2. Ask twin brain to compose authentic postcard & 35mm documentary photo prompt
	raw, err := r.selfCompletion(turnCtx, model, buildTravelMessages(ground, now))
	var out travelOutput
	if err == nil {
		err = decodeSelfJSON(raw, &out)
	}

	var card *selfPostcard
	if err == nil {
		title := trimRunes(strings.TrimSpace(out.Title), 28)
		note := trimRunes(strings.TrimSpace(out.Note), 360)
		if title == "" || note == "" {
			err = errors.New("明信片正文为空")
		} else {
			cid := randomID("trv")
			spot := trimRunes(strings.TrimSpace(out.Spot), 40)
			if spot == "" {
				spot = ground.City
			}
			c := selfPostcard{
				ID:          cid,
				Day:         now.Local().Format(time.DateOnly),
				CreatedAt:   now.Unix(),
				Destination: spot,
				Country:     ground.Country,
				Weather:     ground.Weather,
				LocalTime:   ground.LocalTime,
				Happening:   trimRunes(strings.TrimSpace(out.Happening), 60),
				Title:       title,
				Note:        note,
				Souvenir:    trimRunes(strings.TrimSpace(out.Souvenir), 120),
				ImageStatus: "skipped",
			}
			// 3. Generate 35mm documentary film photograph
			if ep, ok := r.resolveDreamImageEndpoint(turnCtx); ok {
				prompt := r.scrubTravelFilmPrompt(turnCtx, out.ImagePrompt, ground)
				if imgBytes, ext, imgErr := r.generateDreamImage(turnCtx, ep, prompt); imgErr == nil && len(imgBytes) > 0 {
					filename := cid + ext
					if wErr := r.savePostcardImageFile(filename, imgBytes); wErr == nil {
						c.ImageFile = filename
						c.ImageURL = BasePath + "/self/travel/" + cid + "/image"
						c.ImageModel = ep.Model
						c.ImageStatus = "ready"
					} else {
						c.ImageStatus = "failed"
					}
				} else {
					c.ImageStatus = "failed"
					c.ImageModel = ep.Model
				}
			}
			card = &c
		}
	}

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
	a.TravelState.Running = false
	a.TravelState.WantNow = false
	a.TravelState.CurrentDest = ""
	if err != nil || card == nil {
		msg := "这次没寄出明信片"
		if err != nil {
			msg = "出门放风未完成：" + trimRunes(err.Error(), 64)
		}
		a.TravelState.Status = msg
		a.finishRun("failed", doneAt, msg, "", "")
		return r.saveSelf(ctx, s, false)
	}
	r.appendPostcard(a, *card)
	a.TravelState.LastAt = doneAt
	status := fmt.Sprintf("从 %s 寄回明信片《%s》", card.Destination, card.Title)
	if trigger == "auto" {
		status = "悄悄" + status
	}
	a.TravelState.Status = status
	a.finishRun("completed", doneAt, status, "", "")
	return r.saveSelf(ctx, s, false)
}

func (h *Handler) handleSelfPostcardImage(w http.ResponseWriter, req *http.Request, id string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if req.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "请求方法无效")
		return
	}
	id = strings.TrimSpace(id)
	if h.store == nil || !postcardIDPattern.MatchString(id) {
		writeErr(w, http.StatusNotFound, "明信片画面不存在")
		return
	}
	s, err := h.repo.loadSelf(req.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "无法读取明信片")
		return
	}
	idx := slices.IndexFunc(s.attention.TravelState.Postcards, func(c selfPostcard) bool { return c.ID == id && c.ImageFile != "" })
	if idx < 0 {
		writeErr(w, http.StatusNotFound, "明信片画面不存在")
		return
	}
	filename := s.attention.TravelState.Postcards[idx].ImageFile
	if strings.Contains(filename, "/") || strings.Contains(filename, "\\") || strings.Contains(filename, "..") {
		writeErr(w, http.StatusNotFound, "明信片画面不存在")
		return
	}
	root, err := h.repo.openStudy()
	if err != nil {
		writeErr(w, http.StatusNotFound, "明信片目录不可用")
		return
	}
	defer root.Close()
	raw, err := root.ReadFile(path.Join("postcards", filename))
	if err != nil {
		writeErr(w, http.StatusNotFound, "明信片照片已移除")
		return
	}
	_, mime, ok := detectDreamImageExt(raw, "")
	if !ok {
		writeErr(w, http.StatusNotFound, "明信片照片已损坏")
		return
	}
	w.Header().Set("Content-Type", mime)
	_, _ = w.Write(raw)
}
