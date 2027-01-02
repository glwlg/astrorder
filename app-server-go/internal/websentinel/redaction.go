package websentinel

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/url"
	"strings"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/browser"
	"astrorder.dev/app-server/internal/llmcompat"
	"astrorder.dev/app-server/internal/store"
)

var sensitiveQueryParamKeys = map[string]bool{
	"token":         true,
	"access_token":  true,
	"refresh_token": true,
	"id_token":      true,
	"auth_token":    true,
	"api_key":       true,
	"apikey":        true,
	"key":           true,
	"secret":        true,
	"client_secret": true,
	"password":      true,
	"passwd":        true,
	"pwd":           true,
	"auth":          true,
	"authorization": true,
	"session_id":    true,
	"sessionid":     true,
	"session_token": true,
	"ticket":        true,
	"signature":     true,
	"sig":           true,
}

var sniffStructuralKeys = map[string]bool{
	"id":                 true,
	"kind":               true,
	"selector":           true,
	"item_selector":      true,
	"itemSelector":       true,
	"next_page_selector": true,
	"nextPageSelector":   true,
	"extract_type":       true,
	"extractType":        true,
	"attr_name":          true,
	"attrName":           true,
	"method":             true,
	"path":               true,
	"status":             true,
	"matched_count":      true,
	"matchedCount":       true,
	"count":              true,
	"disabled":           true,
	"has_real_links":     true,
	"hasRealLinks":       true,
}

type sentinelRedactor struct {
	svc          *Service
	reg          *browser.RedactionRegistry
	cfg          browser.RedactionConfig
	vaultSecrets map[string]string
	sessionKey   string
	pageURL      string
	pageTitle    string
	channel      string
	kind         string
	fullPage     bool
	disabled     bool
	acc          map[string]*browser.RedactedHitItem
}

func (s *Service) redactorRegistry() *browser.RedactionRegistry {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.redactor == nil {
		s.redactor = browser.NewRedactionRegistry()
	}
	return s.redactor
}

func (s *Service) collectVaultSecrets() map[string]string {
	if s == nil || s.options.SecretValueProvider == nil {
		return nil
	}
	return s.options.SecretValueProvider()
}

func (s *Service) newRedactor(ctx context.Context, sessionKey, pageURL, pageTitle, channel, kind string) *sentinelRedactor {
	cfg := browser.LoadRedactionConfig(ctx, s.options.Store)
	_, fullPage, disabled := browser.MatchSiteRedactionPolicy(pageURL, cfg)
	if strings.TrimSpace(sessionKey) == "" {
		sessionKey = "web-sentinel"
	}
	return &sentinelRedactor{
		svc:          s,
		reg:          s.redactorRegistry(),
		cfg:          cfg,
		vaultSecrets: s.collectVaultSecrets(),
		sessionKey:   sessionKey,
		pageURL:      strings.TrimSpace(pageURL),
		pageTitle:    strings.TrimSpace(pageTitle),
		channel:      channel,
		kind:         kind,
		fullPage:     fullPage,
		disabled:     disabled,
		acc:          make(map[string]*browser.RedactedHitItem),
	}
}

func (r *sentinelRedactor) active() bool {
	return r != nil && r.cfg.Enabled && !r.disabled
}

func (r *sentinelRedactor) Text(text string) string {
	if !r.active() || text == "" {
		return text
	}
	return browser.RedactText(r.reg, r.sessionKey, text, r.cfg, r.vaultSecrets, r.acc)
}

func (r *sentinelRedactor) URL(raw string) string {
	if !r.active() || strings.TrimSpace(raw) == "" {
		return raw
	}
	trimmed := strings.TrimSpace(raw)
	if parsed, err := url.Parse(trimmed); err == nil && parsed.Scheme != "" {
		if parsed.User != nil {
			parsed.User = url.User("[REDACTED]")
		}
		if parsed.RawQuery != "" {
			q := parsed.Query()
			changed := false
			for k, vals := range q {
				lk := strings.ToLower(strings.TrimSpace(k))
				if sensitiveQueryParamKeys[lk] {
					for i := range vals {
						if vals[i] != "" {
							vals[i] = "[REDACTED]"
							changed = true
						}
					}
					q[k] = vals
					continue
				}
				for i, v := range vals {
					if red := r.Text(v); red != v {
						vals[i] = red
						changed = true
					}
				}
				q[k] = vals
			}
			if changed {
				parsed.RawQuery = q.Encode()
			}
		}
		if parsed.Fragment != "" {
			parsed.Fragment = r.Text(parsed.Fragment)
		}
		trimmed = parsed.String()
	}
	return r.Text(trimmed)
}

func (r *sentinelRedactor) StringSlice(in []string) []string {
	if len(in) == 0 {
		return in
	}
	out := make([]string, len(in))
	for i, v := range in {
		out[i] = r.Text(v)
	}
	return out
}

func (r *sentinelRedactor) StringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return in
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = r.Text(v)
	}
	return out
}

func (r *sentinelRedactor) Any(v any, skipKeys map[string]bool) any {
	if !r.active() || v == nil {
		return v
	}
	switch val := v.(type) {
	case string:
		return r.Text(val)
	case []string:
		return r.StringSlice(val)
	case []map[string]string:
		out := make([]map[string]string, len(val))
		for i, m := range val {
			out[i] = r.StringMap(m)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, elem := range val {
			out[i] = r.Any(elem, skipKeys)
		}
		return out
	case map[string]string:
		out := make(map[string]string, len(val))
		for k, s := range val {
			if skipKeys[k] {
				out[k] = s
			} else if strings.EqualFold(k, "url") || strings.EqualFold(k, "page_url") || strings.EqualFold(k, "pageUrl") || strings.EqualFold(k, "detail_url") {
				out[k] = r.URL(s)
			} else {
				out[k] = r.Text(s)
			}
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, sub := range val {
			if skipKeys[k] {
				out[k] = sub
				continue
			}
			if str, ok := sub.(string); ok && (strings.EqualFold(k, "url") || strings.EqualFold(k, "page_url") || strings.EqualFold(k, "pageUrl") || strings.EqualFold(k, "detail_url")) {
				out[k] = r.URL(str)
				continue
			}
			out[k] = r.Any(sub, skipKeys)
		}
		return out
	default:
		return v
	}
}

// Screenshot applies global full-page site redaction policy (SiteRules[].FullPageMask)
// to base64 screenshots before storage or external dispatch.
func (r *sentinelRedactor) Screenshot(rawShot string) (string, bool) {
	trimmed := strings.TrimSpace(rawShot)
	if trimmed == "" || !r.active() || !r.fullPage {
		return trimmed, false
	}

	prefix := ""
	mimeType := "image/png"
	payload := trimmed
	if strings.HasPrefix(trimmed, "data:") {
		if idx := strings.Index(trimmed, ","); idx > 0 {
			prefix = trimmed[:idx+1]
			header := trimmed[5:idx]
			if semi := strings.Index(header, ";"); semi > 0 {
				if mt := strings.TrimSpace(header[:semi]); mt != "" {
					mimeType = mt
				}
			}
			payload = trimmed[idx+1:]
		}
	}

	redactedB64, outMime, err := browser.RenderRedactedScreenshot(
		payload,
		mimeType,
		nil,
		r.cfg.RenderMode,
		r.cfg.ShowBanner,
		"SITE PROTECTED BY ASTRORDER REDACTION",
		1,
		"[REDACTED:SITE_PROTECTED]",
	)
	if err != nil {
		// Fail closed when full-page mask is explicitly required on this site and the image could not be decoded.
		if r.svc != nil && r.svc.logger != nil {
			r.svc.logger.Warn("web-sentinel failed to mask full-page protected screenshot; dropping raw image", "url", r.pageURL, "error", err)
		}
		return "", true
	}

	r.acc["[REDACTED:SITE_PROTECTED]|fullpage"] = &browser.RedactedHitItem{
		Placeholder:   "[REDACTED:SITE_PROTECTED]",
		CompactLabel:  "[R:SITE]",
		Category:      "fullpage",
		CategoryGroup: "selector",
		CategoryLabel: "整页保护",
		RuleName:      "站点整页遮罩",
		ValueHash:     "fullpage",
		ValuePreview:  "[整页已遮罩]",
		Count:         1,
	}

	if prefix != "" {
		return fmt.Sprintf("data:%s;base64,%s", outMime, redactedB64), true
	}
	// Ensure valid base64 output
	if _, decErr := base64.StdEncoding.DecodeString(redactedB64); decErr != nil {
		return "", true
	}
	return redactedB64, true
}

func (r *sentinelRedactor) RecordAudit(ctx context.Context, agentID, kindLabel string) *browser.RedactionSummary {
	if r == nil {
		return nil
	}
	summary := browser.BuildRedactionSummary(r.active(), r.acc, kindLabel)
	if !summary.Redacted || r.svc == nil || r.svc.options.Store == nil {
		return summary
	}
	aid := strings.TrimSpace(agentID)
	if aid == "" {
		aid = PluginID
	}
	ev := browser.RedactionEventRecord{
		AgentID:      aid,
		AgentName:    browser.NormalizeAgentName(aid),
		SessionKey:   r.sessionKey,
		Channel:      r.channel,
		Kind:         r.kind,
		URL:          r.pageURL,
		Domain:       browser.ExtractDomain(r.pageURL),
		Title:        r.Text(r.pageTitle),
		HitCount:     summary.Count,
		UniqueValues: summary.UniqueValues,
		Categories:   summary.Categories,
		Items:        summary.Items,
	}
	_ = browser.RecordRedactionEvent(ctx, r.svc.options.Store, ev)
	return summary
}

func redactCandidateBlocks(red *sentinelRedactor, in []PageCandidateBlock) []PageCandidateBlock {
	if len(in) == 0 {
		return nil
	}
	out := make([]PageCandidateBlock, len(in))
	for i, c := range in {
		cp := c
		cp.Label = red.Text(c.Label)
		cp.SampleText = red.Text(c.SampleText)
		if len(c.DetectedFields) > 0 {
			cp.DetectedFields = make([]map[string]string, len(c.DetectedFields))
			for j, f := range c.DetectedFields {
				fCopy := make(map[string]string, len(f))
				for k, v := range f {
					if k == "selector" || k == "extract_type" || k == "extractType" || k == "attr_name" || k == "attrName" {
						fCopy[k] = v
					} else {
						fCopy[k] = red.Text(v)
					}
				}
				cp.DetectedFields[j] = fCopy
			}
		}
		if len(c.SampleRows) > 0 {
			cp.SampleRows = make([]map[string]string, len(c.SampleRows))
			for j, row := range c.SampleRows {
				cp.SampleRows[j] = red.StringMap(row)
			}
		}
		out[i] = cp
	}
	return out
}

func redactNextButtons(red *sentinelRedactor, in []PageNextButton) []PageNextButton {
	if len(in) == 0 {
		return nil
	}
	out := make([]PageNextButton, len(in))
	for i, b := range in {
		out[i] = PageNextButton{
			Selector: b.Selector,
			Text:     red.Text(b.Text),
			Disabled: b.Disabled,
		}
	}
	return out
}

func redactRecordedAPIs(red *sentinelRedactor, in []RecordedAPICall) []RecordedAPICall {
	if len(in) == 0 {
		return nil
	}
	out := make([]RecordedAPICall, len(in))
	for i, api := range in {
		cp := api
		cp.URL = red.URL(api.URL)
		if len(api.SampleRecord) > 0 {
			if m, ok := red.Any(api.SampleRecord, sniffStructuralKeys).(map[string]any); ok {
				cp.SampleRecord = m
			}
		}
		out[i] = cp
	}
	return out
}

func redactIngestRequest(red *sentinelRedactor, req IngestEventRequest) IngestEventRequest {
	cp := req
	cp.RuleName = red.Text(req.RuleName)
	cp.PageURL = red.URL(req.PageURL)
	cp.PageTitle = red.Text(req.PageTitle)
	cp.RawText = red.Text(req.RawText)
	cp.DataFileContent = red.Text(req.DataFileContent)
	cp.RemovedItemTitles = red.StringSlice(req.RemovedItemTitles)
	cp.ActiveItemTitles = red.StringSlice(req.ActiveItemTitles)
	cp.Diff = EventDiff{
		Before:        red.Text(req.Diff.Before),
		After:         red.Text(req.Diff.After),
		AddedItems:    red.StringSlice(req.Diff.AddedItems),
		RemovedItems:  red.StringSlice(req.Diff.RemovedItems),
		NumericBefore: req.Diff.NumericBefore,
		NumericAfter:  req.Diff.NumericAfter,
		NumericDelta:  req.Diff.NumericDelta,
		Summary:       red.Text(req.Diff.Summary),
	}
	if len(req.Fields) > 0 {
		cp.Fields = red.StringMap(req.Fields)
	}
	if req.ScreenshotBase64 != "" {
		cp.ScreenshotBase64, _ = red.Screenshot(req.ScreenshotBase64)
	}
	if len(req.Items) > 0 {
		cp.Items = make([]IngestItemDetail, len(req.Items))
		for i, it := range req.Items {
			ic := cloneIngestItemDetail(it)
			ic.Title = red.Text(ic.Title)
			ic.Summary = red.Text(ic.Summary)
			ic.DetailURL = red.URL(ic.DetailURL)
			ic.DetailBody = red.Text(ic.DetailBody)
			ic.DetailDiagnostic = red.Text(ic.DetailDiagnostic)
			if len(ic.DetailFields) > 0 {
				ic.DetailFields = red.StringMap(ic.DetailFields)
			}
			if ic.ScreenshotBase64 != "" {
				ic.ScreenshotBase64, _ = red.Screenshot(ic.ScreenshotBase64)
			}
			cp.Items[i] = ic
		}
	}
	return cp
}

// shouldBlockExternalHelperLLM checks global governance sensitivity rules before allowing
// Web Sentinel AI Copilot prompts to be dispatched to an unmasked external LLM endpoint.
func (s *Service) shouldBlockExternalHelperLLM(ctx context.Context, cfg aiprovider.ResolvedModel, texts ...string) bool {
	if s == nil || s.options.Store == nil {
		return false
	}
	govCfg, err := s.options.Store.ReadProjectGovernance(ctx)
	if err != nil {
		return false
	}
	combined := strings.Join(texts, "\n")
	if strings.TrimSpace(combined) == "" {
		return false
	}
	eval := store.EvaluateSensitivity(govCfg, "", "", "", "", combined, nil)
	if !eval.Hit {
		return false
	}

	// Governance sensitivity rule matched: only allow trusted/masked/self-hosted/private channels.
	if cfg.SensitiveSafe != nil {
		return !*cfg.SensitiveSafe
	}
	proto := llmcompat.NormalizeProtocol(cfg.Protocol)
	if proto == llmcompat.ProtocolAgent {
		trust := govCfg.ChannelTrust(cfg.AgentID, cfg.AgentKind, cfg.Model)
		return trust != "self_hosted" && trust != "masked_gateway"
	}
	if govCfg.IsModelSelfHosted(cfg.Model) || aiprovider.IsPrivateEndpoint(cfg.BaseURL) {
		return false
	}
	return true
}
