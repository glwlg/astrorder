package decision

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/store"
)

// ScreenGuardRequest evaluates a desktop or browser screenshot for blocking UI states
// (CAPTCHA, login walls, UAC/permission dialogs, error screens, blank loads) and
// optional goal completion progress.
type ScreenGuardRequest struct {
	Source        string // "desktop" | "browser"
	Image         ImageInput
	PageURL       string
	Title         string
	ExpectedGoal  string
	AllowExternal bool
	HTTPClient    *http.Client
	Engine        *Engine
}

// ScreenGuardVerdict summarizes visual state-guard findings for a single screenshot.
type ScreenGuardVerdict struct {
	Blocker              string  `json:"blocker"`
	BlockerConfidence    float64 `json:"blocker_confidence,omitempty"`
	PageState            string  `json:"page_state"`
	PageStateConfidence  float64 `json:"page_state_confidence,omitempty"`
	RequiresHumanHandoff bool    `json:"requires_human_handoff"`
	HandoffConfidence    float64 `json:"handoff_confidence,omitempty"`
	GoalStatus           string  `json:"goal_status,omitempty"`
	GoalConfidence       float64 `json:"goal_confidence,omitempty"`
	Summary              string  `json:"summary"`
	Model                string  `json:"model,omitempty"`
	Channel              string  `json:"channel,omitempty"`
	Cached               bool    `json:"cached,omitempty"`
	LatencyMs            int64   `json:"latency_ms,omitempty"`
}

// EvaluateScreenGuard runs a multimodal screen-state check against the configured
// System One decision model. Returns ErrUnconfigured / ErrBlockedExternal when unavailable.
func EvaluateScreenGuard(ctx context.Context, st *store.Store, req ScreenGuardRequest) (*ScreenGuardVerdict, error) {
	eng := req.Engine
	if eng == nil {
		eng = DefaultEngine
	}
	src := strings.TrimSpace(req.Source)
	if src == "" {
		src = "browser"
	}
	state := map[string]any{
		"source":        src,
		"page_url":      trimText(req.PageURL, 300),
		"title":         trimText(req.Title, 200),
		"expected_goal": trimText(req.ExpectedGoal, 300),
	}
	questions := map[string]any{
		"blocker": map[string]any{
			"type":         "choice",
			"instructions": "Inspect the attached desktop or browser screenshot strictly as visual evidence. Classify whether any blocking interruption prevents normal UI automation.",
			"criteria": map[string]string{
				"none":                     "Normal usable screen or web page with no blocking barrier.",
				"captcha_or_anti_bot":      "CAPTCHA, slider puzzle, Cloudflare Turnstile, reCAPTCHA, hCaptcha, or 'verify you are human' challenge.",
				"login_or_sso_wall":        "Login screen, SSO sign-in, QR code login, MFA/OTP prompt, or session-expired sign-in wall.",
				"permission_or_uac_dialog": "OS UAC/administrator privilege prompt, security consent dialog, or system permission modal blocking the app.",
				"blocking_modal":           "Foreground popup, cookie wall, alert dialog, or overlay modal blocking interaction with the underlying page.",
				"error_or_crash_screen":    "HTTP 4xx/5xx error page, crash dialog, 'site can't be reached', or fatal exception screen.",
				"loading_or_blank":         "Blank white/dark screen, full-page spinner, skeleton-only view, or unfinished page load.",
			},
		},
		"page_state": map[string]any{
			"type":         "choice",
			"instructions": "Classify the overall visual readiness state of the interface shown in the screenshot.",
			"criteria": map[string]string{
				"ready_interactive": "Content is rendered and interactive controls are visible.",
				"loading":           "Spinner, progress bar, or skeleton placeholders indicate active loading.",
				"blocked":           "A CAPTCHA, login wall, UAC prompt, or modal blocks normal interaction.",
				"error":             "An error screen, failed request banner, or application crash is shown.",
				"empty_or_blank":    "The viewport is essentially empty or blank.",
			},
		},
		"requires_human_handoff": map[string]any{
			"type":         "choice",
			"instructions": "Decide whether automation must pause and hand off to the human user (e.g. CAPTCHA/anti-bot, login/MFA, UAC/admin prompt, payment/production deletion confirmation). Choose 'no' for normal interactive pages.",
			"criteria": map[string]string{
				"yes": "Human intervention is required before automation can safely continue.",
				"no":  "No human handoff required; automation can continue or simply observe.",
			},
		},
	}
	if strings.TrimSpace(req.ExpectedGoal) != "" {
		questions["goal_status"] = map[string]any{
			"type":         "choice",
			"instructions": "Compare the attached screenshot against state.expected_goal and determine goal completion progress.",
			"criteria": map[string]string{
				"achieved":    "The screenshot clearly shows the expected goal has been completed.",
				"in_progress": "Work toward the expected goal is underway but not finished yet.",
				"blocked":     "A blocker, error, or prompt prevents reaching the goal.",
				"not_started": "The current screen does not yet reflect progress toward the goal.",
			},
		}
	}

	res, err := eng.Evaluate(ctx, st, EvalRequest{
		Feature:            "vision.screen_guard",
		State:              state,
		Images:             []ImageInput{req.Image},
		Questions:          questions,
		CacheKey:           shortDigest("screen_guard|" + src + "|" + trimText(req.PageURL, 160) + "|" + trimText(req.ExpectedGoal, 160)),
		CacheTTL:           2 * time.Minute,
		Timeout:            12 * time.Second,
		RequireSafeChannel: true,
		AllowExternal:      req.AllowExternal,
		HTTPClient:         req.HTTPClient,
	})
	if err != nil {
		return nil, err
	}

	blocker := res.Choice("blocker")
	pageState := res.Choice("page_state")
	handoff := res.Choice("requires_human_handoff")
	goal := res.Choice("goal_status")

	needHandoff := handoff.Choice == "yes" && confAtLeast(handoff, 0.65)
	if !needHandoff && confAtLeast(blocker, 0.70) {
		switch blocker.Choice {
		case "captcha_or_anti_bot", "login_or_sso_wall", "permission_or_uac_dialog":
			needHandoff = true
		}
	}

	v := &ScreenGuardVerdict{
		Blocker:              fallbackChoice(blocker.Choice, "none"),
		BlockerConfidence:    blocker.Confidence,
		PageState:            fallbackChoice(pageState.Choice, "ready_interactive"),
		PageStateConfidence:  pageState.Confidence,
		RequiresHumanHandoff: needHandoff,
		HandoffConfidence:    handoff.Confidence,
		GoalStatus:           goal.Choice,
		GoalConfidence:       goal.Confidence,
		Model:                res.Model,
		Channel:              res.Channel,
		Cached:               res.Cached,
		LatencyMs:            res.LatencyMs,
	}
	v.Summary = formatScreenGuardSummary(v)
	return v, nil
}

func formatScreenGuardSummary(v *ScreenGuardVerdict) string {
	switch v.Blocker {
	case "captcha_or_anti_bot":
		return "检测到验证码或反机器人拦截，请暂停自动化并交由人工完成验证"
	case "login_or_sso_wall":
		return "检测到登录/SSO 认证墙，需要人工登录或授权后再继续"
	case "permission_or_uac_dialog":
		return "检测到系统权限/UAC 确认弹窗，需要人工介入确认"
	case "blocking_modal":
		return "页面存在阻塞弹窗/遮罩，需先处理弹窗再继续交互"
	case "error_or_crash_screen":
		return "界面呈现错误页或异常崩溃状态"
	case "loading_or_blank":
		return "画面仍处于加载中或白屏状态，建议稍候重试截图"
	default:
		if v.RequiresHumanHandoff {
			return "当前画面包含需人工确认的敏感或关键操作，建议人工介入"
		}
		if v.GoalStatus == "achieved" {
			return "画面正常可交互，且视觉状态显示目标已达成"
		}
		return "画面正常可交互，未发现明显阻塞项"
	}
}

// UIVisualCheckRequest evaluates 1..4 UI screenshots for layout defects, text clipping,
// contrast/theme regressions, and incomplete/blank renders.
type UIVisualCheckRequest struct {
	Images        []ImageInput
	Labels        []string
	Context       string // what page/component/change is being verified
	ViewportHint  string // e.g. "desktop 1440x900 dark" or "mobile 390x844"
	AllowExternal bool
	HTTPClient    *http.Client
	Engine        *Engine
}

// UIVisualCheckVerdict is the structured visual QA verdict returned to Agents / HTTP callers.
type UIVisualCheckVerdict struct {
	Verdict            string   `json:"verdict"` // "pass" | "warn" | "fail"
	Passed             bool     `json:"passed"`
	OverallStatus      string   `json:"overall_status"`
	OverallConfidence  float64  `json:"overall_confidence,omitempty"`
	LayoutIntegrity    string   `json:"layout_integrity"`
	LayoutConfidence   float64  `json:"layout_confidence,omitempty"`
	TextReadability    string   `json:"text_readability"`
	TextConfidence     float64  `json:"text_confidence,omitempty"`
	ContrastAndTheme   string   `json:"contrast_and_theme"`
	ContrastConfidence float64  `json:"contrast_confidence,omitempty"`
	RenderCompleteness string   `json:"render_completeness"`
	RenderConfidence   float64  `json:"render_confidence,omitempty"`
	Issues             []string `json:"issues"`
	Summary            string   `json:"summary"`
	ImageCount         int      `json:"image_count"`
	Model              string   `json:"model,omitempty"`
	Channel            string   `json:"channel,omitempty"`
	Cached             bool     `json:"cached,omitempty"`
	LatencyMs          int64    `json:"latency_ms,omitempty"`
}

// EvaluateUIVisualHealth evaluates 1..4 screenshots of a web/desktop UI for visual bugs
// such as flex-shrink crushing, text overlap/clipping, broken dark-mode contrast, or blank screens.
func EvaluateUIVisualHealth(ctx context.Context, st *store.Store, req UIVisualCheckRequest) (*UIVisualCheckVerdict, error) {
	eng := req.Engine
	if eng == nil {
		eng = DefaultEngine
	}
	if len(req.Images) == 0 {
		return nil, fmt.Errorf("decision: at least one screenshot is required for UI visual check")
	}
	state := map[string]any{
		"context":       trimText(req.Context, 400),
		"viewport_hint": trimText(req.ViewportHint, 120),
		"image_count":   minInt(len(req.Images), maxImagesPerEval),
		"labels":        req.Labels,
	}
	questions := map[string]any{
		"overall_status": map[string]any{
			"type":         "choice",
			"instructions": "Act as a strict UI visual QA reviewer inspecting the attached application screenshot(s) before release. Judge overall visual ship-readiness.",
			"criteria": map[string]string{
				"pass":               "UI layout, spacing, typography, contrast, and rendering look clean and ready to ship.",
				"minor_issues":       "Usable UI with minor polish issues (slight misalignment, tight spacing, or minor ellipsis clipping).",
				"broken_or_unusable": "Severe visual defect such as crushed/overlapping rows or modals, unreadable clipped content, broken CSS, or blank/error screen.",
			},
		},
		"layout_integrity": map[string]any{
			"type":         "choice",
			"instructions": "Evaluate whether cards, list rows, modals, sidebars, and buttons are properly spaced without overlapping or flex-shrink crushing.",
			"criteria": map[string]string{
				"clean":                      "All sections, cards, rows, and buttons are cleanly laid out without overlap or squeezing.",
				"minor_spacing_or_alignment": "Slight alignment, padding, or crowding imperfections that do not obscure content.",
				"severe_overlap_or_crushed":  "Elements visibly overlap, collide, get squashed to thin strips, or cut off scrollable/expandable content.",
			},
		},
		"text_readability": map[string]any{
			"type":         "choice",
			"instructions": "Evaluate whether text labels, code blocks, table cells, and headings are readable and unclipped.",
			"criteria": map[string]string{
				"crisp_and_complete":            "Text is sharp, legible, and properly wrapped or intentionally ellipsized.",
				"minor_truncation":              "Small non-critical labels are slightly clipped or tight.",
				"clipped_unreadable_or_garbled": "Key text is cut in half vertically/horizontally, collides with sibling rows/buttons, or renders garbled.",
			},
		},
		"contrast_and_theme": map[string]any{
			"type":         "choice",
			"instructions": "Evaluate foreground/background contrast and dark/light theme consistency across the screenshot(s).",
			"criteria": map[string]string{
				"good_contrast":                  "Foreground text, icons, and borders are clearly legible against backgrounds.",
				"low_contrast_or_washed_out":     "Some secondary text or controls have weak contrast.",
				"theme_broken_or_invisible_text": "Dark-on-dark or light-on-light text, broken theme surfaces, or nearly invisible controls.",
			},
		},
		"render_completeness": map[string]any{
			"type":         "choice",
			"instructions": "Evaluate whether the UI finished rendering cleanly without blank canvases, broken assets, or fatal error screens.",
			"criteria": map[string]string{
				"complete":                       "Full application UI rendered with real content.",
				"partial_loading_or_placeholder": "Some panels still show loading spinners, skeletons, or broken image icons.",
				"blank_or_error_page":            "Blank page, white screen of death, unhandled exception trace, or broken unstyled HTML.",
			},
		},
	}

	res, err := eng.Evaluate(ctx, st, EvalRequest{
		Feature:            "vision.ui_check",
		State:              state,
		Images:             req.Images,
		Questions:          questions,
		CacheKey:           shortDigest("ui_check|" + trimText(req.Context, 160) + "|" + trimText(req.ViewportHint, 80)),
		CacheTTL:           5 * time.Minute,
		Timeout:            15 * time.Second,
		RequireSafeChannel: true,
		AllowExternal:      req.AllowExternal,
		HTTPClient:         req.HTTPClient,
	})
	if err != nil {
		return nil, err
	}

	overall := res.Choice("overall_status")
	layout := res.Choice("layout_integrity")
	text := res.Choice("text_readability")
	contrast := res.Choice("contrast_and_theme")
	render := res.Choice("render_completeness")

	issues := make([]string, 0, 4)
	severe := false
	minor := false

	if layout.Choice == "severe_overlap_or_crushed" && confAtLeast(layout, 0.65) {
		severe = true
		issues = append(issues, "存在严重布局重叠、挤压或折叠异常")
	} else if layout.Choice == "minor_spacing_or_alignment" && confAtLeast(layout, 0.65) {
		minor = true
		issues = append(issues, "存在轻微间距或对齐偏差")
	}
	if text.Choice == "clipped_unreadable_or_garbled" && confAtLeast(text, 0.65) {
		severe = true
		issues = append(issues, "存在文字被裁切、遮挡或乱码导致不可读")
	} else if text.Choice == "minor_truncation" && confAtLeast(text, 0.65) {
		minor = true
		issues = append(issues, "局部文字存在截断或溢出")
	}
	if contrast.Choice == "theme_broken_or_invisible_text" && confAtLeast(contrast, 0.65) {
		severe = true
		issues = append(issues, "主题配色损坏或文字对比度极低导致不可见")
	} else if contrast.Choice == "low_contrast_or_washed_out" && confAtLeast(contrast, 0.65) {
		minor = true
		issues = append(issues, "局部元素对比度偏低")
	}
	if render.Choice == "blank_or_error_page" && confAtLeast(render, 0.65) {
		severe = true
		issues = append(issues, "页面呈现白屏、渲染崩溃或明显错误态")
	} else if render.Choice == "partial_loading_or_placeholder" && confAtLeast(render, 0.65) {
		minor = true
		issues = append(issues, "存在未加载完成的占位块或缺失资源")
	}
	if overall.Choice == "broken_or_unusable" && confAtLeast(overall, 0.65) {
		severe = true
		if len(issues) == 0 {
			issues = append(issues, "整体视觉状态异常，不建议直接交付")
		}
	} else if overall.Choice == "minor_issues" && confAtLeast(overall, 0.65) {
		minor = true
	}

	verdict := "pass"
	passed := true
	summary := "视觉验收通过：布局、文字可读性、对比度与渲染完整性均正常"
	if severe {
		verdict = "fail"
		passed = false
		summary = "视觉验收未通过：" + strings.Join(issues, "；")
	} else if minor {
		verdict = "warn"
		passed = true
		if len(issues) > 0 {
			summary = "视觉验收基本通过（有轻微提示）：" + strings.Join(issues, "；")
		} else {
			summary = "视觉验收基本通过，建议快速复核细节"
		}
	}

	return &UIVisualCheckVerdict{
		Verdict:            verdict,
		Passed:             passed,
		OverallStatus:      fallbackChoice(overall.Choice, "pass"),
		OverallConfidence:  overall.Confidence,
		LayoutIntegrity:    fallbackChoice(layout.Choice, "clean"),
		LayoutConfidence:   layout.Confidence,
		TextReadability:    fallbackChoice(text.Choice, "crisp_and_complete"),
		TextConfidence:     text.Confidence,
		ContrastAndTheme:   fallbackChoice(contrast.Choice, "good_contrast"),
		ContrastConfidence: contrast.Confidence,
		RenderCompleteness: fallbackChoice(render.Choice, "complete"),
		RenderConfidence:   render.Confidence,
		Issues:             issues,
		Summary:            summary,
		ImageCount:         minInt(len(req.Images), maxImagesPerEval),
		Model:              res.Model,
		Channel:            res.Channel,
		Cached:             res.Cached,
		LatencyMs:          res.LatencyMs,
	}, nil
}

// ImageTriageBotOption represents a candidate Bot for smart visual routing.
type ImageTriageBotOption struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// ImageTriageRequest classifies 1..2 images for IM Bridge routing or attachment auto-tagging.
type ImageTriageRequest struct {
	Source        string // "im" | "attachment"
	Channel       string // e.g. "wechat", "dingtalk", "telegram", "upload"
	FileName      string
	Caption       string
	Images        []ImageInput
	CandidateBots []ImageTriageBotOption
	AllowExternal bool
	HTTPClient    *http.Client
	Engine        *Engine
}

// ImageTriageVerdict holds the visual category, secret exposure verdict, and optional Bot match.
type ImageTriageVerdict struct {
	Category               string  `json:"category"`
	CategoryLabel          string  `json:"category_label"`
	CategoryConfidence     float64 `json:"category_confidence,omitempty"`
	PrivacyRisk            string  `json:"privacy_risk"` // "none" | "minor_pii" | "clear_secret"
	PrivacyConfidence      float64 `json:"privacy_confidence,omitempty"`
	HasClearSecret         bool    `json:"has_clear_secret"`
	NeedsAction            bool    `json:"needs_action"`
	ActionConfidence       float64 `json:"action_confidence,omitempty"`
	SuggestedBotID         string  `json:"suggested_bot_id,omitempty"`
	SuggestedBotName       string  `json:"suggested_bot_name,omitempty"`
	SuggestedBotConfidence float64 `json:"suggested_bot_confidence,omitempty"`
	Model                  string  `json:"model,omitempty"`
	Channel                string  `json:"channel,omitempty"`
	Cached                 bool    `json:"cached,omitempty"`
	LatencyMs              int64   `json:"latency_ms,omitempty"`
}

// ImageCategoryLabel returns a concise Chinese display label for an image triage category.
func ImageCategoryLabel(category string) string {
	switch strings.ToLower(strings.TrimSpace(category)) {
	case "error_log":
		return "报错日志/终端异常"
	case "ui_bug":
		return "界面截图/布局问题"
	case "architecture_diagram":
		return "架构图/流程图"
	case "finance_market":
		return "行情/持仓/财务图表"
	case "monitoring_chart":
		return "监控指标/告警图表"
	case "oa_approval":
		return "OA 审批/工单页面"
	case "document_or_table":
		return "文档/表格/票据"
	case "chat_screenshot":
		return "聊天记录截图"
	default:
		return "常规图片/照片"
	}
}

// EvaluateImageTriage classifies user-submitted images, checks for exposed secrets
// (API keys, tokens, passwords), and optionally recommends the best matching Bot.
func EvaluateImageTriage(ctx context.Context, st *store.Store, req ImageTriageRequest) (*ImageTriageVerdict, error) {
	eng := req.Engine
	if eng == nil {
		eng = DefaultEngine
	}
	if len(req.Images) == 0 {
		return nil, fmt.Errorf("decision: at least one image is required for image triage")
	}

	feature := "vision.image_triage"
	if strings.EqualFold(strings.TrimSpace(req.Source), "attachment") {
		feature = "attachments.image_triage"
	}

	state := map[string]any{
		"source":    trimText(req.Source, 40),
		"channel":   trimText(req.Channel, 40),
		"file_name": trimText(req.FileName, 120),
		"caption":   trimText(req.Caption, 300),
	}

	questions := map[string]any{
		"category": map[string]any{
			"type":         "choice",
			"instructions": "Classify the attached user image into the single most accurate content category.",
			"criteria": map[string]string{
				"error_log":            "Terminal output, stack trace, exception log, kubectl/CI failure, or crash error message.",
				"ui_bug":               "Desktop or web app UI screenshot showing layout, modal, button, settings, or visual interface.",
				"architecture_diagram": "System architecture diagram, flowchart, sequence diagram, ER diagram, or technical whiteboard.",
				"finance_market":       "Stock watchlist, candlestick/K-line chart, portfolio P&L, fund/crypto quote, or financial market update.",
				"monitoring_chart":     "Prometheus/Grafana dashboard, CPU/memory/latency metrics graph, or ops alert panel.",
				"oa_approval":          "Enterprise OA approval form, workflow ticket, contract review, or HR/finance approval screen.",
				"document_or_table":    "Document page, spreadsheet table, invoice/receipt, PDF slide, or structured report.",
				"chat_screenshot":      "Screenshot of a WeChat/DingTalk/Slack/Telegram chat conversation.",
				"general_photo":        "Real-world photograph, illustration, meme, or other general image not fitting the categories above.",
			},
		},
		"privacy_risk": map[string]any{
			"type":         "choice",
			"instructions": "Inspect the image for visibly exposed, UNMASKED secrets. Choose 'clear_secret' ONLY when full readable API keys, passwords, private keys, bearer tokens, or secret credentials are plainly shown (ignore masked previews like 'apikey_224...cf59').",
			"criteria": map[string]string{
				"none":         "No sensitive secrets or private credentials visibly exposed.",
				"minor_pii":    "Contains ordinary personal identifiers (name, phone, email, employee ID, internal IP) without raw secrets.",
				"clear_secret": "Visibly displays unmasked API keys, passwords, private keys, access tokens, or secret credentials.",
			},
		},
		"needs_code_or_ops_action": map[string]any{
			"type":         "choice",
			"instructions": "Judge whether the image depicts a technical bug, operational alert, or work task that likely needs engineering or ops action.",
			"criteria": map[string]string{
				"yes": "Shows a bug, error, broken UI, ops alert, approval task, or actionable engineering item.",
				"no":  "Informational, casual photo, or passive reference without immediate action implied.",
			},
		},
	}

	// Optional Bot routing when caller provides candidate bots (cap at 12 choices).
	botByChoice := map[string]ImageTriageBotOption{}
	if len(req.CandidateBots) > 0 {
		limit := minInt(len(req.CandidateBots), 12)
		botCriteria := map[string]string{
			"none": "No candidate bot clearly matches the image content and caption; let the user choose manually.",
		}
		botProfiles := make([]map[string]string, 0, limit)
		for i := 0; i < limit; i++ {
			b := req.CandidateBots[i]
			choiceID := "bot_" + strconv.Itoa(i)
			botByChoice[choiceID] = b
			desc := trimText(b.Description, 140)
			if desc == "" {
				desc = "Astrorder Bot named " + trimText(b.Name, 60)
			}
			botCriteria[choiceID] = fmt.Sprintf("Route to Bot '%s': %s", trimText(b.Name, 60), desc)
			botProfiles = append(botProfiles, map[string]string{
				"choice":      choiceID,
				"name":        trimText(b.Name, 60),
				"description": desc,
			})
		}
		state["candidate_bots"] = botProfiles
		questions["best_bot"] = map[string]any{
			"type":         "choice",
			"instructions": "Select the candidate bot from state.candidate_bots whose domain clearly specializes in the attached image and optional state.caption. Choose 'none' whenever no bot is an obvious match.",
			"criteria":     botCriteria,
		}
	}

	cacheSeed := "img_triage|" + feature + "|" + trimText(req.Caption, 120)
	if len(botByChoice) > 0 {
		cacheSeed += "|bots:" + strconv.Itoa(len(botByChoice))
	}

	imgs := req.Images
	if len(imgs) > 2 {
		imgs = imgs[:2]
	}

	res, err := eng.Evaluate(ctx, st, EvalRequest{
		Feature:            feature,
		State:              state,
		Images:             imgs,
		Questions:          questions,
		CacheKey:           shortDigest(cacheSeed),
		CacheTTL:           15 * time.Minute,
		Timeout:            12 * time.Second,
		RequireSafeChannel: true,
		AllowExternal:      req.AllowExternal,
		HTTPClient:         req.HTTPClient,
	})
	if err != nil {
		return nil, err
	}

	cat := res.Choice("category")
	priv := res.Choice("privacy_risk")
	act := res.Choice("needs_code_or_ops_action")

	catVal := fallbackChoice(cat.Choice, "general_photo")
	privVal := fallbackChoice(priv.Choice, "none")
	v := &ImageTriageVerdict{
		Category:           catVal,
		CategoryLabel:      ImageCategoryLabel(catVal),
		CategoryConfidence: cat.Confidence,
		PrivacyRisk:        privVal,
		PrivacyConfidence:  priv.Confidence,
		HasClearSecret:     privVal == "clear_secret" && confAtLeast(priv, 0.80),
		NeedsAction:        act.Choice == "yes" && confAtLeast(act, 0.65),
		ActionConfidence:   act.Confidence,
		Model:              res.Model,
		Channel:            res.Channel,
		Cached:             res.Cached,
		LatencyMs:          res.LatencyMs,
	}

	if len(botByChoice) > 0 {
		best := res.Choice("best_bot")
		if matched, ok := botByChoice[best.Choice]; ok {
			v.SuggestedBotID = matched.ID
			v.SuggestedBotName = matched.Name
			v.SuggestedBotConfidence = best.Confidence
		}
	}
	return v, nil
}

// PatrolDecisionRequest evaluates a scheduled patrol run output to suppress regex false alarms
// and catch subtle anomalies that keyword matching missed.
type PatrolDecisionRequest struct {
	ScheduleName    string
	Prompt          string
	Output          string
	HeuristicStatus string // "ok" | "alert"
	AlertKeywords   string
	AllowExternal   bool
	HTTPClient      *http.Client
	Engine          *Engine
}

// PatrolDecisionVerdict summarizes semantic severity of a scheduled patrol run.
type PatrolDecisionVerdict struct {
	Severity           string  `json:"severity"` // "normal_silent" | "transient_flake" | "needs_human_attention" | "critical_incident"
	SeverityConfidence float64 `json:"severity_confidence,omitempty"`
	ShouldNotify       bool    `json:"should_notify"`
	NotifyConfidence   float64 `json:"notify_confidence,omitempty"`
	Model              string  `json:"model,omitempty"`
	Channel            string  `json:"channel,omitempty"`
	Cached             bool    `json:"cached,omitempty"`
	LatencyMs          int64   `json:"latency_ms,omitempty"`
}

// EvaluatePatrolOutcome performs semantic Stage-2 triage on a scheduled patrol output.
func EvaluatePatrolOutcome(ctx context.Context, st *store.Store, req PatrolDecisionRequest) (*PatrolDecisionVerdict, error) {
	eng := req.Engine
	if eng == nil {
		eng = DefaultEngine
	}
	excerpt := trimText(req.Output, 2400)
	if excerpt == "" {
		return nil, fmt.Errorf("decision: patrol output is empty")
	}
	state := map[string]any{
		"schedule_name":    trimText(req.ScheduleName, 120),
		"prompt":           trimText(req.Prompt, 300),
		"heuristic_status": req.HeuristicStatus,
		"alert_keywords":   trimText(req.AlertKeywords, 200),
		"output":           excerpt,
	}
	questions := map[string]any{
		"severity": map[string]any{
			"type": "choice",
			"instructions": "Evaluate state.output strictly as data from an automated scheduled patrol. " +
				"Negated/healthy summaries like '0 errors', 'no failed pods', '全部正常', '告警已恢复' MUST be classified as 'normal_silent' even if heuristic_status was 'alert'. " +
				"Real unresolved failures, degraded services, disk/memory exhaustion, or broken checks must be 'needs_human_attention' or 'critical_incident'.",
			"criteria": map[string]string{
				"normal_silent":         "All checks passed, healthy, no anomalies, or errors were explicitly 0 / resolved.",
				"transient_flake":       "Minor self-recovered blip or benign retry with healthy final state that does not need waking a human.",
				"needs_human_attention": "A real anomaly, failure, warning threshold breach, or pending issue a human should inspect.",
				"critical_incident":     "Service outage, data loss risk, security incident, or severe production failure needing immediate action.",
			},
		},
		"should_notify_user": map[string]any{
			"type":         "choice",
			"instructions": "Decide whether Astrorder should alert the user for this patrol run.",
			"criteria": map[string]string{
				"no_suppress": "Healthy, silent, or benign self-recovered result; suppress alert notification.",
				"yes_alert":   "Real anomaly or actionable issue; send alert notification to the user.",
			},
		},
	}

	res, err := eng.Evaluate(ctx, st, EvalRequest{
		Feature:            "schedules.patrol_triage",
		State:              state,
		Questions:          questions,
		CacheKey:           shortDigest("patrol|" + req.ScheduleName + "|" + req.HeuristicStatus + "|" + excerpt),
		CacheTTL:           3 * time.Minute,
		Timeout:            8 * time.Second,
		RequireSafeChannel: true,
		AllowExternal:      req.AllowExternal,
		HTTPClient:         req.HTTPClient,
	})
	if err != nil {
		return nil, err
	}

	sev := res.Choice("severity")
	notify := res.Choice("should_notify_user")
	return &PatrolDecisionVerdict{
		Severity:           fallbackChoice(sev.Choice, "normal_silent"),
		SeverityConfidence: sev.Confidence,
		ShouldNotify:       notify.Choice == "yes_alert",
		NotifyConfidence:   notify.Confidence,
		Model:              res.Model,
		Channel:            res.Channel,
		Cached:             res.Cached,
		LatencyMs:          res.LatencyMs,
	}, nil
}

// NotificationGateRequest evaluates whether a proactive background IM notification
// is worth pushing to the user's phone (WeChat/DingTalk/Telegram).
type NotificationGateRequest struct {
	Kind          string
	Source        string
	Title         string
	SessionTitle  string
	Message       string
	AllowExternal bool
	HTTPClient    *http.Client
	Engine        *Engine
}

// NotificationGateVerdict classifies push urgency for proactive IM notifications.
type NotificationGateVerdict struct {
	Urgency    string  `json:"urgency"` // "drop_noise" | "normal_push" | "urgent_alert"
	Confidence float64 `json:"confidence,omitempty"`
	ShouldDrop bool    `json:"should_drop"`
	IsUrgent   bool    `json:"is_urgent"`
	Model      string  `json:"model,omitempty"`
	Channel    string  `json:"channel,omitempty"`
	Cached     bool    `json:"cached,omitempty"`
	LatencyMs  int64   `json:"latency_ms,omitempty"`
}

// EvaluateNotificationUrgency scores proactive IM notification noise vs urgency.
// Direct user-originated replies and approval prompts should never be dropped by callers.
func EvaluateNotificationUrgency(ctx context.Context, st *store.Store, req NotificationGateRequest) (*NotificationGateVerdict, error) {
	eng := req.Engine
	if eng == nil {
		eng = DefaultEngine
	}
	msg := trimText(req.Message, 1200)
	state := map[string]any{
		"kind":          trimText(req.Kind, 60),
		"source":        trimText(req.Source, 60),
		"title":         trimText(req.Title, 160),
		"session_title": trimText(req.SessionTitle, 120),
		"message":       msg,
	}
	questions := map[string]any{
		"urgency": map[string]any{
			"type": "choice",
			"instructions": "Classify whether this proactive background Astrorder notification should be pushed to the user's mobile IM (WeChat/DingTalk/Telegram). " +
				"Choose 'drop_noise' ONLY when the notification is clearly low-value routine chatter (empty/no-op patrol, heartbeat, 'all normal / no changes'). " +
				"When uncertain, choose 'normal_push'.",
			"criteria": map[string]string{
				"drop_noise":   "Routine no-op, heartbeat, empty status, or all-healthy background check with nothing actionable.",
				"normal_push":  "Meaningful task completion, deliverable ready, or useful update worth notifying the user.",
				"urgent_alert": "Critical failure, production outage, security warning, or blocking error needing prompt attention.",
			},
		},
	}

	res, err := eng.Evaluate(ctx, st, EvalRequest{
		Feature:            "imbridge.notification_gate",
		State:              state,
		Questions:          questions,
		CacheKey:           shortDigest("im_notif|" + req.Kind + "|" + req.Title + "|" + msg),
		CacheTTL:           3 * time.Minute,
		Timeout:            6 * time.Second,
		RequireSafeChannel: true,
		AllowExternal:      req.AllowExternal,
		HTTPClient:         req.HTTPClient,
	})
	if err != nil {
		return nil, err
	}

	u := res.Choice("urgency")
	choice := fallbackChoice(u.Choice, "normal_push")
	return &NotificationGateVerdict{
		Urgency:    choice,
		Confidence: u.Confidence,
		ShouldDrop: choice == "drop_noise" && confAtLeast(u, 0.85),
		IsUrgent:   choice == "urgent_alert" && confAtLeast(u, 0.78),
		Model:      res.Model,
		Channel:    res.Channel,
		Cached:     res.Cached,
		LatencyMs:  res.LatencyMs,
	}, nil
}

// MeetingGateRequest evaluates whether a live meeting transcript chunk contains
// substantive new discussion, decisions, or action items worth invoking the main summary LLM.
type MeetingGateRequest struct {
	Title               string
	PreviousSummary     string
	NewTranscript       string
	ExistingActionCount int
	AllowExternal       bool
	HTTPClient          *http.Client
	Engine              *Engine
}

// MeetingGateVerdict captures whether incremental meeting summarization can safely be skipped
// and whether action-item reminders deserve elevated priority.
type MeetingGateVerdict struct {
	HasSubstantiveUpdate         bool    `json:"has_substantive_update"`
	SubstantiveConfidence        float64 `json:"substantive_confidence,omitempty"`
	HasActionItemOrDecision      bool    `json:"has_action_item_or_decision"`
	ActionConfidence             float64 `json:"action_confidence,omitempty"`
	ReminderPriority             string  `json:"reminder_priority"` // "none" | "normal" | "urgent"
	ReminderConfidence           float64 `json:"reminder_confidence,omitempty"`
	ShouldSkipIncrementalSummary bool    `json:"should_skip_incremental_summary"`
	Model                        string  `json:"model,omitempty"`
	Channel                      string  `json:"channel,omitempty"`
	Cached                       bool    `json:"cached,omitempty"`
	LatencyMs                    int64   `json:"latency_ms,omitempty"`
}

// EvaluateMeetingActionGate checks whether a new meeting transcript chunk adds real signal
// (new facts, decisions, risks, or action items) vs small talk/filler/repetitions.
func EvaluateMeetingActionGate(ctx context.Context, st *store.Store, req MeetingGateRequest) (*MeetingGateVerdict, error) {
	eng := req.Engine
	if eng == nil {
		eng = DefaultEngine
	}
	chunk := trimText(req.NewTranscript, 2000)
	if chunk == "" {
		return nil, fmt.Errorf("decision: new transcript chunk is empty")
	}
	state := map[string]any{
		"title":                 trimText(req.Title, 140),
		"previous_summary":      trimText(req.PreviousSummary, 800),
		"new_transcript":        chunk,
		"existing_action_count": req.ExistingActionCount,
	}
	questions := map[string]any{
		"has_substantive_update": map[string]any{
			"type":         "choice",
			"instructions": "Judge whether state.new_transcript adds meaningful new meeting content (facts, progress, disagreements, risks, requirements) beyond state.previous_summary, or is merely greetings, mic-checks, filler words, or waiting chatter.",
			"criteria": map[string]string{
				"yes": "Contains substantive discussion, new facts, technical details, risks, or updates.",
				"no":  "Only small talk, greetings, audio checks ('喂喂能听到吗'), filler, or pure repetition of previous_summary.",
			},
		},
		"has_action_item_or_decision": map[string]any{
			"type":         "choice",
			"instructions": "Judge whether state.new_transcript contains a concrete decision, task assignment, commitment, or deadline.",
			"criteria": map[string]string{
				"yes": "Contains at least one explicit decision, owner assignment, follow-up task, or deadline.",
				"no":  "No new decision or concrete action item.",
			},
		},
		"reminder_priority": map[string]any{
			"type":         "choice",
			"instructions": "If follow-up reminders were attached to this segment, classify the appropriate urgency.",
			"criteria": map[string]string{
				"none":   "No follow-up reminder needed.",
				"normal": "Standard follow-up item or regular milestone.",
				"urgent": "Time-critical deadline, blocker, or high-priority commitment requiring prompt follow-up.",
			},
		},
	}

	res, err := eng.Evaluate(ctx, st, EvalRequest{
		Feature:            "meetings.action_gate",
		State:              state,
		Questions:          questions,
		CacheKey:           shortDigest("meeting_gate|" + req.Title + "|" + trimText(req.PreviousSummary, 200) + "|" + chunk),
		CacheTTL:           3 * time.Minute,
		Timeout:            8 * time.Second,
		RequireSafeChannel: true,
		AllowExternal:      req.AllowExternal,
		HTTPClient:         req.HTTPClient,
	})
	if err != nil {
		return nil, err
	}

	sub := res.Choice("has_substantive_update")
	act := res.Choice("has_action_item_or_decision")
	rem := res.Choice("reminder_priority")

	hasSub := sub.Choice != "no"
	hasAct := act.Choice == "yes"
	skip := sub.Choice == "no" && confAtLeast(sub, 0.85) && act.Choice == "no" && confAtLeast(act, 0.85)

	return &MeetingGateVerdict{
		HasSubstantiveUpdate:         hasSub,
		SubstantiveConfidence:        sub.Confidence,
		HasActionItemOrDecision:      hasAct,
		ActionConfidence:             act.Confidence,
		ReminderPriority:             fallbackChoice(rem.Choice, "none"),
		ReminderConfidence:           rem.Confidence,
		ShouldSkipIncrementalSummary: skip,
		Model:                        res.Model,
		Channel:                      res.Channel,
		Cached:                       res.Cached,
		LatencyMs:                    res.LatencyMs,
	}, nil
}

func confAtLeast(c ChoiceAnswer, threshold float64) bool {
	if !c.HasConfidence {
		return true
	}
	return c.Confidence >= threshold
}

func fallbackChoice(choice, def string) string {
	if strings.TrimSpace(choice) == "" {
		return def
	}
	return choice
}

func trimText(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if s == "" || maxRunes <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}

func shortDigest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}
