package websentinel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/llmcompat"
)

// PageCandidateBlock summarizes one repeating list/table/card block detected on a webpage.
type PageCandidateBlock struct {
	ID             string              `json:"id"`
	Kind           string              `json:"kind"` // table | product_grid | ecommerce_grid | list
	Label          string              `json:"label,omitempty"`
	ItemSelector   string              `json:"item_selector"`
	MatchedCount   int                 `json:"matched_count"`
	HasRealLinks   bool                `json:"has_real_links,omitempty"`
	DetectedFields []map[string]string `json:"detected_fields,omitempty"`
	SampleRows     []map[string]string `json:"sample_rows,omitempty"`
	SampleText     string              `json:"sample_text,omitempty"`
}

// PageNextButton summarizes a candidate pagination button found on a webpage.
type PageNextButton struct {
	Selector string `json:"selector"`
	Text     string `json:"text"`
	Disabled bool   `json:"disabled"`
}

// RecordedAPICall summarizes a captured XHR/Fetch JSON response from the page.
type RecordedAPICall struct {
	ID           string              `json:"id"`
	URL          string              `json:"url"`
	Method       string              `json:"method"`
	Status       int                 `json:"status"`
	ArrayPaths   []APIArrayCandidate `json:"array_paths,omitempty"`
	SampleKeys   []string            `json:"sample_keys,omitempty"`
	SampleRecord map[string]any      `json:"sample_record,omitempty"`
}

type APIArrayCandidate struct {
	Path       string   `json:"path"`
	Count      int      `json:"count"`
	SampleKeys []string `json:"sample_keys,omitempty"`
}

// AIPlanRequest asks Astrorder's Helper LLM to configure a scrape or watch rule from plain language.
type AIPlanRequest struct {
	Goal        string               `json:"goal"`
	Intent      string               `json:"intent,omitempty"` // scrape | watch | auto
	PageURL     string               `json:"page_url"`
	PageTitle   string               `json:"page_title"`
	Candidates  []PageCandidateBlock `json:"candidates,omitempty"`
	NextButtons []PageNextButton     `json:"next_buttons,omitempty"`
	RecentAPIs  []RecordedAPICall    `json:"recent_apis,omitempty"`
	DOMOutline  string               `json:"dom_outline,omitempty"`
}

// AIPlanField defines a suggested extraction column.
type AIPlanField struct {
	Name        string `json:"name"`
	Selector    string `json:"selector"`
	ExtractType string `json:"extract_type"` // text | price | href | src | attr
	AttrName    string `json:"attr_name,omitempty"`
}

// AIPlanDetailTable configures automatic sub-table extraction inside an opened detail drawer/page.
type AIPlanDetailTable struct {
	Enabled       bool   `json:"enabled"`
	TableSelector string `json:"table_selector,omitempty"`
	ExpandRows    bool   `json:"expand_rows"`
	ColumnPrefix  string `json:"column_prefix,omitempty"`
	MaxRows       int    `json:"max_rows,omitempty"`
}

// AIPlanDetailEnrich describes AI-planned two-stage detail page / drawer drill-down.
type AIPlanDetailEnrich struct {
	Enabled             bool               `json:"enabled"`
	Mode                string             `json:"mode"` // tab | fetch | click_row | api_replay
	LinkColumn          string             `json:"link_column,omitempty"`
	ClickTargetSelector string             `json:"click_target_selector,omitempty"`
	ClickTargetText     string             `json:"click_target_text,omitempty"`
	AutoExtractBody     bool               `json:"auto_extract_body"`
	MaxDetails          int                `json:"max_details"`
	DelayMs             int                `json:"delay_ms"`
	DetailTable         *AIPlanDetailTable `json:"detail_table,omitempty"`
	Fields              []AIPlanField      `json:"fields,omitempty"`
}

// AIPlanResponse is returned by POST /api/v1/web-sentinel/bridge/ai/plan.
type AIPlanResponse struct {
	OK               bool                `json:"ok"`
	UsedLLM          bool                `json:"used_llm"`
	Intent           string              `json:"intent"` // scrape | watch
	Name             string              `json:"name"`
	Explanation      string              `json:"explanation"`
	Mode             string              `json:"mode"` // list | single
	ItemSelector     string              `json:"item_selector"`
	Selector         string              `json:"selector,omitempty"`
	Fields           []AIPlanField       `json:"fields"`
	PaginationMode   string              `json:"pagination_mode"` // click_next | scroll_load | api_replay | none
	NextPageSelector string              `json:"next_page_selector,omitempty"`
	MaxPages         int                 `json:"max_pages"`
	PreScrollPage    bool                `json:"pre_scroll_page"`
	DetailEnrich     *AIPlanDetailEnrich `json:"detail_enrich,omitempty"`
	ConditionType    string              `json:"condition_type,omitempty"`
	ConditionValue   string              `json:"condition_value,omitempty"`
	PromptTemplate   string              `json:"prompt_template,omitempty"`
	DeliverFormat    string              `json:"deliver_format,omitempty"`
}

// AIHealRequest asks Astrorder's Helper LLM to repair a broken CSS selector after a website redesign.
type AIHealRequest struct {
	OldSelector  string               `json:"old_selector"`
	RuleName     string               `json:"rule_name"`
	SampleBefore string               `json:"sample_before,omitempty"`
	PageURL      string               `json:"page_url"`
	PageTitle    string               `json:"page_title"`
	Candidates   []PageCandidateBlock `json:"candidates,omitempty"`
	DOMOutline   string               `json:"dom_outline,omitempty"`
}

// AIHealResponse returns the repaired CSS selector.
type AIHealResponse struct {
	OK          bool   `json:"ok"`
	UsedLLM     bool   `json:"used_llm"`
	NewSelector string `json:"new_selector"`
	Confidence  string `json:"confidence"` // high | medium | low
	Explanation string `json:"explanation"`
}

// AICleanRequest asks Astrorder's Helper LLM to split dirty text columns into clean structured columns.
type AICleanRequest struct {
	Instruction string              `json:"instruction"`
	Columns     []string            `json:"columns"`
	Rows        []map[string]string `json:"rows"`
}

// AICleanResponse returns the enriched columns and rows.
type AICleanResponse struct {
	OK          bool                `json:"ok"`
	UsedLLM     bool                `json:"used_llm"`
	AddedCols   []string            `json:"added_columns"`
	Columns     []string            `json:"columns"`
	Rows        []map[string]string `json:"rows"`
	Explanation string              `json:"explanation"`
}

func (s *Service) resolveHelperLLM(ctx context.Context) aiprovider.ResolvedModel {
	if s.options.Store == nil {
		return aiprovider.ResolvedModel{}
	}
	return aiprovider.ResolveDefault(ctx, s.options.Store)
}

func (s *Service) callHelperJSON(ctx context.Context, systemPrompt, userPrompt string, maxTokens int, sensitivityInputs ...string) (string, bool, error) {
	cfg := s.resolveHelperLLM(ctx)
	if !cfg.IsConfigured() {
		return "", false, nil
	}
	if s.shouldBlockExternalHelperLLM(ctx, cfg, sensitivityInputs...) {
		if s.logger != nil {
			s.logger.Warn("web-sentinel blocked unmasked external helper LLM call due to governance sensitivity rules", "provider", cfg.ProviderID, "model", cfg.Model)
		}
		return "", false, nil
	}
	client := &http.Client{Timeout: 45 * time.Second}
	callCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	res, err := llmcompat.CompleteChat(callCtx, client, cfg.ToChatRequest(maxTokens, []llmcompat.ChatMessage{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userPrompt},
	}))
	if err != nil {
		return "", false, err
	}
	if res.Status >= 400 || strings.TrimSpace(res.Content) == "" {
		return "", false, fmt.Errorf("helper llm status %d: %s", res.Status, llmcompat.ExtractErrorMessage(res.Raw))
	}
	return extractJSONObjectString(res.Content), true, nil
}

func extractJSONObjectString(raw string) string {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimPrefix(trimmed, "```json")
	trimmed = strings.TrimPrefix(trimmed, "```")
	trimmed = strings.TrimSuffix(trimmed, "```")
	trimmed = strings.TrimSpace(trimmed)
	start := strings.IndexAny(trimmed, "{[")
	if start < 0 {
		return trimmed
	}
	openCh := trimmed[start]
	closeCh := byte('}')
	if openCh == '[' {
		closeCh = ']'
	}
	end := strings.LastIndexByte(trimmed, closeCh)
	if end > start {
		return trimmed[start : end+1]
	}
	return trimmed[start:]
}

// PlanWithAI builds a ready-to-run ScrapeTask or WatchRule from plain Chinese/English goal + page candidates.
func (s *Service) PlanWithAI(ctx context.Context, req AIPlanRequest) AIPlanResponse {
	fallback := buildHeuristicPlan(req)

	red := s.newRedactor(ctx, "websentinel:ai_plan", req.PageURL, req.PageTitle, "websentinel.ai_copilot", "page_content")
	compactReq, _ := json.Marshal(map[string]any{
		"goal":         red.Text(strings.TrimSpace(req.Goal)),
		"intent":       req.Intent,
		"page_url":     red.URL(req.PageURL),
		"page_title":   red.Text(req.PageTitle),
		"candidates":   redactCandidateBlocks(red, req.Candidates),
		"next_buttons": redactNextButtons(red, req.NextButtons),
		"recent_apis":  redactRecordedAPIs(red, req.RecentAPIs),
		"dom_outline":  red.Text(truncateRunes(req.DOMOutline, 2500)),
	})
	red.RecordAudit(ctx, PluginID, "AI 采集规划")

	sysPrompt := `你是「星序网页哨兵」AI 采集与监控架构师。用户是完全不懂 CSS 选择器的小白，请你根据用户的一句话需求和页面嗅探到的候选数据块，返回一个严格合法的 JSON 配置对象（不要输出任何 Markdown 围栏或多余文字）。

必须输出如下 JSON 结构：
{
  "intent": "scrape 或 watch（采集数据填 scrape，持续监控提醒填 watch）",
  "name": "简短中文任务名",
  "explanation": "用一句话向小白解释你帮他选了什么区域、哪些字段、翻页方式以及是否开启了二级详情下钻",
  "mode": "list 或 single",
  "item_selector": "必须严格从 candidates 中挑选最匹配的 item_selector",
  "selector": "单元素监控时的 CSS 选择器（list 模式可与 item_selector 相同）",
  "fields": [
    {"name": "字段名", "selector": "严格从对应 candidate.detected_fields 中复用的真实行内相对选择器（找不到时留空 \"\" 取整行，严禁凭空编造 td:nth-child 或不存在的 a）", "extract_type": "text|price|href|src|attr"}
  ],
  "pagination_mode": "click_next 或 scroll_load 或 none",
  "next_page_selector": "严格从 next_buttons 中挑选未禁用的下一页按钮 selector（没有就留空）",
  "max_pages": 5,
  "pre_scroll_page": true,
  "detail_enrich": {
    "enabled": false,
    "mode": "tab 或 fetch 或 click_row",
    "link_column": "若列表有真实 href 字段则填该字段名；若无真实 href（如点击弹抽屉）则留空并把 mode 设为 click_row",
    "click_target_selector": "click_row 时可选的行内点击选择器（留空自动按 click_target_text 或标题点击）",
    "click_target_text": "click_row 时按按钮文字点击（例如「查看详情」），不怕动态混淆类名",
    "auto_extract_body": true,
    "max_details": 20,
    "delay_ms": 650,
    "detail_table": {
      "enabled": false,
      "expand_rows": true,
      "max_rows": 200
    }
  },
  "condition_type": "list_added|number_increased|any_change|contains|regex",
  "condition_value": "",
  "deliver_format": "csv 或 markdown 或 json",
  "prompt_template": "给 Agent 的分析提示词（采集可用 {{task.name}} {{scrape.pages}} {{scrape.count}} {{scrape.data}}；监控可用 {{rule.name}} {{diff.summary}} {{diff.added}} {{page.url}}）"
}

硬性原则：
1. 严禁凭空编造页面不存在的 CSS 选择器（比如在 div 列表里乱写 td:nth-child(1) 或不存在的 a），必须直接复用 candidates[].item_selector、candidates[].detected_fields[].selector 和 next_buttons[].selector。
2. 当用户需求提到「详情 / 下钻 / 点进去 / 审批内容 / 完整内容 / 明细 / 规格参数 / detail」时，必须开启 detail_enrich.enabled=true 且 auto_extract_body=true：
   - 如果所选 candidate 的 has_real_links=true 且 fields 中有真实 href 列，设 detail_enrich.mode="tab"（电商/动态页）或 "fetch"，link_column 填该 href 列名；
   - 如果所选 candidate 的 has_real_links=false（例如企业 OA 列表或商家后台无 <a href>，靠点击「查看详情」弹抽屉或跳详情页），严禁编造假的 a 链接字段，必须设 detail_enrich.mode="click_row"、link_column=""，并将按钮文字（如「查看详情」）写入 click_target_text！
   - 当用户需求提到「抽屉里的表格 / 明细表 / 流量明细 / 子表 / 表格数据」时，开启 detail_enrich.detail_table.enabled=true、expand_rows=true，auto_extract_body=false，并设 deliver_format="csv"。
3. 若页面是电商商品网格（kind=product_grid 或 ecommerce_grid），开启 pre_scroll_page=true，价格字段设 extract_type="price"，默认 deliver_format="csv"。
4. 根据用户 goal 里的数字（如“前3页”“前10页”）准确设置 max_pages。`

	rawJSON, usedLLM, err := s.callHelperJSON(ctx, sysPrompt, string(compactReq), 1800, req.Goal, req.PageTitle, req.PageURL, req.DOMOutline)
	if err != nil || !usedLLM || rawJSON == "" {
		return fallback
	}

	var parsed AIPlanResponse
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		return fallback
	}
	parsed.OK = true
	parsed.UsedLLM = true
	if parsed.Intent == "" {
		parsed.Intent = fallback.Intent
	}
	if parsed.Name == "" {
		parsed.Name = fallback.Name
	}
	if parsed.Mode == "" {
		parsed.Mode = fallback.Mode
	}
	if parsed.ItemSelector == "" {
		parsed.ItemSelector = fallback.ItemSelector
	}
	if parsed.Selector == "" {
		parsed.Selector = parsed.ItemSelector
	}
	if len(parsed.Fields) == 0 {
		parsed.Fields = fallback.Fields
	}
	if parsed.PaginationMode == "" {
		parsed.PaginationMode = fallback.PaginationMode
	}
	if parsed.NextPageSelector == "" && parsed.PaginationMode == "click_next" {
		parsed.NextPageSelector = fallback.NextPageSelector
	}
	if parsed.MaxPages <= 0 || parsed.MaxPages > 200 {
		parsed.MaxPages = fallback.MaxPages
	}
	if parsed.Explanation == "" {
		parsed.Explanation = fallback.Explanation
	}
	if parsed.DeliverFormat == "" {
		parsed.DeliverFormat = fallback.DeliverFormat
	}
	// Guarantee detail drill-down is configured whenever user explicitly asked for detail content
	if fallback.DetailEnrich != nil && fallback.DetailEnrich.Enabled {
		if parsed.DetailEnrich == nil || !parsed.DetailEnrich.Enabled {
			parsed.DetailEnrich = fallback.DetailEnrich
			if !strings.Contains(parsed.Explanation, "下钻") && !strings.Contains(parsed.Explanation, "详情") {
				parsed.Explanation += "，并已自动开启二级详情页下钻"
			}
		} else {
			if parsed.DetailEnrich.MaxDetails <= 0 || parsed.DetailEnrich.MaxDetails > 200 {
				parsed.DetailEnrich.MaxDetails = fallback.DetailEnrich.MaxDetails
			}
			if parsed.DetailEnrich.DelayMs <= 0 {
				parsed.DetailEnrich.DelayMs = fallback.DetailEnrich.DelayMs
			}
			if parsed.DetailEnrich.Mode == "" {
				parsed.DetailEnrich.Mode = fallback.DetailEnrich.Mode
			}
			if parsed.DetailEnrich.Mode != "click_row" && strings.TrimSpace(parsed.DetailEnrich.LinkColumn) == "" {
				if fallback.DetailEnrich.LinkColumn != "" {
					parsed.DetailEnrich.LinkColumn = fallback.DetailEnrich.LinkColumn
				} else {
					parsed.DetailEnrich.Mode = "click_row"
				}
			}
			if parsed.DetailEnrich.DetailTable == nil && fallback.DetailEnrich.DetailTable != nil && fallback.DetailEnrich.DetailTable.Enabled {
				parsed.DetailEnrich.DetailTable = fallback.DetailEnrich.DetailTable
			}
			if parsed.DetailEnrich.ClickTargetText == "" && fallback.DetailEnrich.ClickTargetText != "" {
				parsed.DetailEnrich.ClickTargetText = fallback.DetailEnrich.ClickTargetText
			}
			if len(parsed.DetailEnrich.Fields) == 0 && (parsed.DetailEnrich.DetailTable == nil || !parsed.DetailEnrich.DetailTable.Enabled) {
				parsed.DetailEnrich.AutoExtractBody = true
			}
		}
	}
	return parsed
}

var goalPagesRe = regexp.MustCompile(`(?:前|抓|采|翻)\s*(\d{1,3})\s*页`)

func goalRequestsDetailDrillDown(goal string) bool {
	lower := strings.ToLower(strings.TrimSpace(goal))
	for _, kw := range []string{"详情", "抽屉", "下钻", "钻取", "点进", "进入查看", "进页面", "明细", "完整内容", "正文", "审批内容", "参数表", "detail", "drawer", "drill"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func goalRequestsDetailTable(goal string) bool {
	lower := strings.ToLower(strings.TrimSpace(goal))
	hasTableWord := false
	for _, kw := range []string{"表格", "明细", "子表", "数据表", "table"} {
		if strings.Contains(lower, kw) {
			hasTableWord = true
			break
		}
	}
	return hasTableWord && goalRequestsDetailDrillDown(goal)
}

func buildHeuristicPlan(req AIPlanRequest) AIPlanResponse {
	goal := strings.TrimSpace(req.Goal)
	lowerGoal := strings.ToLower(goal)
	intent := strings.ToLower(strings.TrimSpace(req.Intent))
	if intent != "scrape" && intent != "watch" {
		if strings.Contains(lowerGoal, "监控") || strings.Contains(lowerGoal, "提醒") || strings.Contains(lowerGoal, "通知") || strings.Contains(lowerGoal, "变") {
			intent = "watch"
		} else {
			intent = "scrape"
		}
	}

	maxPages := 5
	if m := goalPagesRe.FindStringSubmatch(goal); len(m) == 2 {
		var n int
		_, _ = fmt.Sscanf(m[1], "%d", &n)
		if n >= 1 && n <= 100 {
			maxPages = n
		}
	}

	var best *PageCandidateBlock
	if len(req.Candidates) > 0 {
		best = &req.Candidates[0]
	}

	fields := []AIPlanField{}
	itemSel := ""
	preScroll := false
	isProduct := false
	hrefColName := ""
	hasRealLinks := false
	if best != nil {
		itemSel = best.ItemSelector
		isProduct = best.Kind == "product_grid" || best.Kind == "ecommerce_grid"
		preScroll = isProduct
		hasRealLinks = best.HasRealLinks
		for _, f := range best.DetectedFields {
			extType := nonEmpty(f["extractType"], f["extract_type"], "text")
			if extType == "href" && hrefColName == "" {
				hrefColName = f["name"]
				hasRealLinks = true
			}
			fields = append(fields, AIPlanField{
				Name:        f["name"],
				Selector:    f["selector"],
				ExtractType: extType,
			})
		}
	}

	nextSel := ""
	paginationMode := "none"
	for _, btn := range req.NextButtons {
		if !btn.Disabled && strings.TrimSpace(btn.Selector) != "" {
			nextSel = btn.Selector
			paginationMode = "click_next"
			break
		}
	}
	if paginationMode == "none" && isProduct {
		paginationMode = "scroll_load"
	}

	var detailEnrich *AIPlanDetailEnrich
	wantsDetailTable := goalRequestsDetailTable(goal)
	clickTargetText := ""
	if strings.Contains(goal, "查看详情") {
		clickTargetText = "查看详情"
	}
	if intent == "scrape" && goalRequestsDetailDrillDown(goal) {
		var detailTable *AIPlanDetailTable
		if wantsDetailTable {
			detailTable = &AIPlanDetailTable{
				Enabled:    true,
				ExpandRows: true,
				MaxRows:    200,
			}
		}
		if hasRealLinks && hrefColName != "" && !strings.Contains(goal, "抽屉") {
			detailEnrich = &AIPlanDetailEnrich{
				Enabled:         true,
				Mode:            "tab",
				LinkColumn:      hrefColName,
				AutoExtractBody: !wantsDetailTable,
				MaxDetails:      20,
				DelayMs:         650,
				DetailTable:     detailTable,
			}
		} else {
			detailEnrich = &AIPlanDetailEnrich{
				Enabled:         true,
				Mode:            "click_row",
				ClickTargetText: clickTargetText,
				AutoExtractBody: !wantsDetailTable,
				MaxDetails:      20,
				DelayMs:         750,
				DetailTable:     detailTable,
			}
		}
	}

	name := truncateRunes(nonEmpty(req.PageTitle, "网页智能方案"), 18)
	if intent == "watch" {
		name += " 监控"
	} else {
		name += " 采集"
	}

	explanation := "已自动嗅探页面主数据区"
	if best != nil {
		explanation = fmt.Sprintf("已自动识别到页面主数据区（%d 条记录，%d 个字段）", best.MatchedCount, len(fields))
		if nextSel != "" {
			explanation += fmt.Sprintf("及「下一页」按钮（默认翻 %d 页）", maxPages)
		}
	}
	if detailEnrich != nil && detailEnrich.Enabled {
		if detailEnrich.DetailTable != nil && detailEnrich.DetailTable.Enabled {
			explanation += "，已自动开启「点击抽屉/详情提取明细表格并按行 1:N 展开」"
		} else if detailEnrich.Mode == "click_row" {
			explanation += "，已自动开启「模拟点击行下钻详情」并提取详情正文"
		} else {
			explanation += fmt.Sprintf("，已自动开启按「%s」下钻详情页并提取正文", detailEnrich.LinkColumn)
		}
	}

	deliverFormat := "markdown"
	if isProduct || wantsDetailTable {
		deliverFormat = "csv"
	}

	return AIPlanResponse{
		OK:               true,
		UsedLLM:          false,
		Intent:           intent,
		Name:             name,
		Explanation:      explanation,
		Mode:             "list",
		ItemSelector:     itemSel,
		Selector:         itemSel,
		Fields:           fields,
		PaginationMode:   paginationMode,
		NextPageSelector: nextSel,
		MaxPages:         maxPages,
		PreScrollPage:    preScroll,
		DetailEnrich:     detailEnrich,
		ConditionType:    "list_added",
		DeliverFormat:    deliverFormat,
	}
}

// HealSelectorWithAI repairs a broken CSS selector when a monitored/scraped website changes layout.
func (s *Service) HealSelectorWithAI(ctx context.Context, req AIHealRequest) AIHealResponse {
	fallbackSel := ""
	if len(req.Candidates) > 0 {
		fallbackSel = req.Candidates[0].ItemSelector
	}
	fallback := AIHealResponse{
		OK:          fallbackSel != "",
		UsedLLM:     false,
		NewSelector: fallbackSel,
		Confidence:  "medium",
		Explanation: "已根据页面结构自动匹配最接近的新主列表选择器",
	}

	red := s.newRedactor(ctx, "websentinel:ai_heal", req.PageURL, req.PageTitle, "websentinel.ai_copilot", "page_content")
	redactedReq := AIHealRequest{
		OldSelector:  req.OldSelector,
		RuleName:     red.Text(req.RuleName),
		SampleBefore: red.Text(req.SampleBefore),
		PageURL:      red.URL(req.PageURL),
		PageTitle:    red.Text(req.PageTitle),
		Candidates:   redactCandidateBlocks(red, req.Candidates),
		DOMOutline:   red.Text(req.DOMOutline),
	}
	compact, _ := json.Marshal(redactedReq)
	red.RecordAudit(ctx, PluginID, "AI 选择器自愈")
	sysPrompt := `你是网页 CSS 选择器自愈专家。用户原有选择器失效（页面改版），请根据旧选择器、改版前样本与当前页面探测到的候选块，返回最可靠的新选择器 JSON：
{"new_selector": "精确 CSS 选择器", "confidence": "high|medium|low", "explanation": "简短中文原因"}`

	rawJSON, usedLLM, err := s.callHelperJSON(ctx, sysPrompt, string(compact), 600, req.RuleName, req.SampleBefore, req.PageTitle, req.PageURL, req.DOMOutline)
	if err != nil || !usedLLM || rawJSON == "" {
		return fallback
	}
	var parsed AIHealResponse
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil || strings.TrimSpace(parsed.NewSelector) == "" {
		return fallback
	}
	parsed.OK = true
	parsed.UsedLLM = true
	return parsed
}

var (
	bracketTagRe = regexp.MustCompile(`【([^】]{1,16})】`)
	specUnitRe   = regexp.MustCompile(`(?i)\b(\d+(?:\.\d+)?\s*(?:gb|tb|mb|ml|kg|g|cm|mm|w|mah|hz|寸|英寸|件|装|盒|瓶|个))\b`)
	colorWordRe  = regexp.MustCompile(`(黑色|白色|灰色|银色|金色|蓝色|红色|绿色|粉色|紫色|深空灰|星光色|钛金属|原色)`)
)

// CleanRowsWithAI enriches messy scraped rows (e.g. e-commerce titles) into structured columns.
func (s *Service) CleanRowsWithAI(ctx context.Context, req AICleanRequest) AICleanResponse {
	if len(req.Rows) == 0 {
		return AICleanResponse{OK: true, Columns: req.Columns, Rows: req.Rows, Explanation: "无数据行需要清洗"}
	}

	// Cap LLM batch at 40 rows per call for speed & reliability
	batchLimit := 40
	targetRows := req.Rows
	if len(targetRows) > batchLimit {
		targetRows = targetRows[:batchLimit]
	}

	instruction := nonEmpty(strings.TrimSpace(req.Instruction), "从商品/记录标题中提取结构化列：品牌、型号/规格、颜色/属性、亮点标签")
	red := s.newRedactor(ctx, "websentinel:ai_clean", "", "AI 数据清洗", "websentinel.ai_copilot", "page_content")
	redactedBatch := make([]map[string]string, len(targetRows))
	sensitivityInputs := make([]string, 0, len(targetRows)+1)
	sensitivityInputs = append(sensitivityInputs, instruction)
	for i, row := range targetRows {
		redactedBatch[i] = red.StringMap(row)
		for _, v := range row {
			if strings.TrimSpace(v) != "" {
				sensitivityInputs = append(sensitivityInputs, v)
			}
		}
	}
	payloadJSON, _ := json.Marshal(map[string]any{
		"instruction": red.Text(instruction),
		"rows":        redactedBatch,
	})
	red.RecordAudit(ctx, PluginID, "AI 数据清洗")

	sysPrompt := `你是电商与办公数据清洗专家。请根据用户指令对输入 rows 数组的每一行进行结构化拆列清洗，返回一个严格合法的 JSON 对象（禁止 Markdown 围栏）：
{
  "added_columns": ["新增列名1", "新增列名2"],
  "patches": [
    {"新增列名1": "值", "新增列名2": "值"}
  ],
  "explanation": "一句话说明清洗结果"
}
要求：patches 数组长度必须与输入 rows 完全一致，按原顺序一一对应，提取不到的填 ""。`

	rawJSON, usedLLM, err := s.callHelperJSON(ctx, sysPrompt, string(payloadJSON), 3600, sensitivityInputs...)
	if err == nil && usedLLM && rawJSON != "" {
		var aiOut struct {
			AddedColumns []string            `json:"added_columns"`
			Patches      []map[string]string `json:"patches"`
			Explanation  string              `json:"explanation"`
		}
		if json.Unmarshal([]byte(rawJSON), &aiOut) == nil && len(aiOut.Patches) == len(targetRows) && len(aiOut.AddedColumns) > 0 {
			enriched := make([]map[string]string, len(req.Rows))
			for i, row := range req.Rows {
				cp := make(map[string]string, len(row)+len(aiOut.AddedColumns))
				for k, v := range row {
					cp[k] = red.Text(v)
				}
				if i < len(aiOut.Patches) {
					for _, col := range aiOut.AddedColumns {
						cp[col] = red.Text(strings.TrimSpace(aiOut.Patches[i][col]))
					}
				}
				enriched[i] = cp
			}
			cols := mergeUniqueStrings(req.Columns, aiOut.AddedColumns)
			return AICleanResponse{
				OK:          true,
				UsedLLM:     true,
				AddedCols:   aiOut.AddedColumns,
				Columns:     cols,
				Rows:        enriched,
				Explanation: nonEmpty(aiOut.Explanation, fmt.Sprintf("AI 已完成 %d 条数据智能拆列", len(targetRows))),
			}
		}
	}

	// Deterministic local heuristic fallback when Helper LLM is unconfigured
	addedCols := []string{"卖点标签", "规格参数", "颜色"}
	enriched := make([]map[string]string, len(req.Rows))
	for i, row := range req.Rows {
		cp := make(map[string]string, len(row)+3)
		combined := ""
		for k, v := range row {
			cp[k] = v
			if strings.Contains(k, "标题") || strings.Contains(k, "名称") || strings.Contains(k, "内容") {
				combined += " " + v
			}
		}
		if combined == "" {
			for _, v := range row {
				combined += " " + v
			}
		}
		tags := []string{}
		for _, m := range bracketTagRe.FindAllStringSubmatch(combined, 3) {
			tags = append(tags, m[1])
		}
		specs := []string{}
		for _, m := range specUnitRe.FindAllStringSubmatch(combined, 3) {
			specs = append(specs, strings.TrimSpace(m[1]))
		}
		color := ""
		if cm := colorWordRe.FindStringSubmatch(combined); len(cm) >= 2 {
			color = cm[1]
		}
		cp["卖点标签"] = strings.Join(tags, " / ")
		cp["规格参数"] = strings.Join(specs, " / ")
		cp["颜色"] = color
		enriched[i] = cp
	}
	return AICleanResponse{
		OK:          true,
		UsedLLM:     false,
		AddedCols:   addedCols,
		Columns:     mergeUniqueStrings(req.Columns, addedCols),
		Rows:        enriched,
		Explanation: "未配置辅助 LLM，已使用本地规则自动拆出「卖点标签 / 规格参数 / 颜色」列",
	}
}

func mergeUniqueStrings(base, extra []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(base)+len(extra))
	for _, s := range append(append([]string(nil), base...), extra...) {
		t := strings.TrimSpace(s)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}
