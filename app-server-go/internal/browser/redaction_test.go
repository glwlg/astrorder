package browser

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/store"
)

type testAllowAllAuthorizer struct{}

func (testAllowAllAuthorizer) AuthorizeBrowser(*http.Request) *auth.Error { return nil }

func openTestRedactionStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "redaction-test.db"))
	if err != nil {
		t.Fatalf("open test store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func makeSyntheticPNG(t *testing.T, w, h int, bg color.RGBA) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, bg)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestRedactTextAndDeterministicPlaceholders(t *testing.T) {
	reg := newRedactionRegistry()
	cfg := DefaultRedactionConfig()
	cfg.RenderMode = "label"
	cfg.CustomTerms = []RedactionCustomTerm{
		{ID: "t1", Pattern: "星海科技有限公司", Category: "company", Label: "公司名", Enabled: true},
		{ID: "t2", Pattern: "Project-Nebula", Category: "project", Label: "内部代号", Enabled: true},
	}
	vault := map[string]string{
		"oa.api_secret": "VaultSuperSecret998877",
	}

	input := "客户：星海科技有限公司（项目 Project-Nebula），联系人 13812345678，邮箱 dev@corp.cn，密钥 sk-proj-abcdefghijklmnopqrstuvwx，Vault值 VaultSuperSecret998877，再次提及 星海科技有限公司，非身份证 110105194912310020，真实校验身份证 11010519491231002X。"
	acc := map[string]*RedactedHitItem{}
	out := RedactText(reg, "agy::s1", input, cfg, vault, acc)

	// Company name must reuse the exact same placeholder [REDACTED:CORP#1] twice
	if strings.Count(out, "[REDACTED:CORP#1]") != 2 {
		t.Fatalf("expected deterministic [REDACTED:CORP#1] x2, got: %s", out)
	}
	for _, leaked := range []string{"星海科技有限公司", "Project-Nebula", "13812345678", "dev@corp.cn", "sk-proj-abcdefghijklmnopqrstuvwx", "VaultSuperSecret998877", "11010519491231002X"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("expected %q to be redacted in output: %s", leaked, out)
		}
	}
	// Invalid ID card checksum should NOT be falsely redacted
	if !strings.Contains(out, "110105194912310020") {
		t.Fatalf("invalid checksum ID should not be redacted: %s", out)
	}
	if !strings.Contains(out, "[REDACTED:PROJ#1]") || !strings.Contains(out, "[REDACTED:PHONE#1]") || !strings.Contains(out, "[REDACTED:EMAIL#1]") || !strings.Contains(out, "[REDACTED:TOKEN#1]") || !strings.Contains(out, "[REDACTED:SECRET#1]") || !strings.Contains(out, "[REDACTED:IDCARD#1]") {
		t.Fatalf("missing expected placeholder categories in output: %s", out)
	}

	summary := buildRedactionSummary(true, acc, "页面快照")
	if !summary.Redacted || summary.Count != 8 || summary.UniqueValues != 7 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if !strings.Contains(summary.Notice, "脱敏") || !strings.Contains(summary.Notice, "切勿猜测原文") {
		t.Fatalf("expected clear Agent notice, got: %q", summary.Notice)
	}
}

func TestInPlaceExactLengthRedaction(t *testing.T) {
	cases := []struct {
		category string
		input    string
		seq      int
		want     string
	}{
		{"person", "郭路伟", 1, "脱敏词"},
		{"company", "星辰科技", 1, "脱敏脱敏"},
		{"company", "星辰科技团", 1, "脱敏脱敏词"},
		{"company", "江苏太湖云计算信息技术股份有限公司", 1, "脱敏脱敏脱敏脱敏脱敏脱敏脱敏脱敏词"},
		{"phone", "13812345678", 1, "13000001111"},
		{"phone", "13987654321", 2, "13000002222"},
		{"phone", "138-1234-5678", 1, "130-0000-1111"},
		{"phone", "139 8765 4321", 2, "130 0000 2222"},
		{"project", "Project-Apollo", 1, "Masking-Masked"},
		{"company", "ACME", 1, "MASK"},
		{"company", "Google", 1, "Masked"},
		{"email", "alice@acme.com", 1, "masks@mask.com"},
		{"email", "dev@corp.cn", 1, "red@mask.cn"},
		{"private_ip", "192.168.10.25", 1, "192.000.00.01"},
		{"custom", "星辰Cloud", 1, "脱敏Masks"},
		{"bank_card", "6222 0212 3456 7890", 1, "6200 0000 0000 0001"},
		{"id_card", "11010519491231002X", 1, "110000190001010001"},
	}
	for _, tc := range cases {
		got := GenerateInPlaceReplacement(tc.category, tc.input, tc.seq)
		if got != tc.want {
			t.Fatalf("GenerateInPlaceReplacement(%q, %q, %d) = %q, want %q", tc.category, tc.input, tc.seq, got, tc.want)
		}
		if len([]rune(got)) != len([]rune(tc.input)) {
			t.Fatalf("rune length mismatch for %q -> %q (%d != %d)", tc.input, got, len([]rune(got)), len([]rune(tc.input)))
		}
	}

	// End-to-end RedactText with default inline config
	reg := newRedactionRegistry()
	cfg := DefaultRedactionConfig()
	if cfg.RenderMode != "inline" || cfg.ShowBanner {
		t.Fatalf("expected default render_mode=inline show_banner=false, got mode=%q banner=%v", cfg.RenderMode, cfg.ShowBanner)
	}
	cfg.CustomTerms = []RedactionCustomTerm{
		{ID: "t1", Pattern: "郭路伟", Category: "person", Enabled: true},
		{ID: "t2", Pattern: "星辰科技", Category: "company", Enabled: true},
		{ID: "t3", Pattern: "Project-Apollo", Category: "project", Enabled: true},
	}
	acc := map[string]*RedactedHitItem{}
	out := RedactText(reg, "agy::inline", "负责人 郭路伟，公司 星辰科技，项目 Project-Apollo，手机 13812345678 / 13987654321，邮箱 alice@acme.com", cfg, nil, acc)
	wantOut := "负责人 脱敏词，公司 脱敏脱敏，项目 Masking-Masked，手机 13000001111 / 13000002222，邮箱 masks@mask.com"
	if out != wantOut {
		t.Fatalf("inline RedactText mismatch:\n got: %s\nwant: %s", out, wantOut)
	}
}

func TestRedactionConfigV1MigrationToInline(t *testing.T) {
	ctx := context.Background()
	st := openTestRedactionStore(t)
	// Simulate legacy v1 config saved without config_version
	legacy := map[string]any{
		"enabled":     true,
		"scope":       "model_only",
		"render_mode": "label",
		"show_banner": true,
		"custom_terms": []map[string]any{
			{"id": "t1", "pattern": "郭路伟", "category": "person", "enabled": true},
		},
	}
	if err := st.SetPreference(ctx, redactionConfigPrefKey, legacy, true); err != nil {
		t.Fatalf("seed legacy pref: %v", err)
	}
	loaded := LoadRedactionConfig(ctx, st)
	if loaded.RenderMode != "inline" || loaded.ShowBanner || loaded.ConfigVersion != currentRedactionConfigVersion {
		t.Fatalf("expected v1->v2 migration to inline/no-banner, got %+v", loaded)
	}
	if len(loaded.CustomTerms) != 1 || loaded.CustomTerms[0].Pattern != "郭路伟" {
		t.Fatalf("migration must preserve custom terms, got %+v", loaded.CustomTerms)
	}
	// Explicit v2 user preference must NOT be overwritten on subsequent load
	loaded.RenderMode = "label"
	loaded.ShowBanner = true
	if _, err := SaveRedactionConfig(ctx, st, loaded); err != nil {
		t.Fatalf("save v2 config: %v", err)
	}
	reloaded := LoadRedactionConfig(ctx, st)
	if reloaded.RenderMode != "label" || !reloaded.ShowBanner {
		t.Fatalf("explicit v2 settings should be preserved, got %+v", reloaded)
	}
}

func TestApplyScreenshotRedactionRendersTextPillsAndBanner(t *testing.T) {
	reg := newRedactionRegistry()
	cfg := DefaultRedactionConfig()
	cfg.RenderMode = "label"
	cfg.ShowBanner = true
	rawB64 := makeSyntheticPNG(t, 1280, 720, color.RGBA{R: 255, G: 255, B: 255, A: 255})

	scan := &cdpScanResult{
		DPR: 1,
		VW:  1280,
		VH:  720,
		Matches: []cdpScanMatch{
			{X: 120, Y: 140, W: 220, H: 28, Category: "company", RuleName: "公司名", Value: "星海科技"},
			{X: 120, Y: 210, W: 180, H: 26, Category: "phone", RuleName: "手机号", Value: "13900112233"},
			{X: 120, Y: 280, W: 240, H: 32, Category: "password", RuleName: "密码输入框", Value: "secret-pass"},
		},
	}

	outB64, mime, summary, err := ApplyScreenshotRedaction(reg, "codex::s2", rawB64, "image/png", "https://oa.corp.local/form", cfg, scan, false)
	if err != nil {
		t.Fatalf("ApplyScreenshotRedaction failed: %v", err)
	}
	if mime != "image/png" || outB64 == rawB64 {
		t.Fatalf("expected modified png screenshot")
	}
	if summary == nil || !summary.Redacted || summary.Count != 3 {
		t.Fatalf("unexpected summary: %+v", summary)
	}

	decodedBytes, err := base64.StdEncoding.DecodeString(outB64)
	if err != nil {
		t.Fatalf("decode output png: %v", err)
	}
	if proofPath := strings.TrimSpace(os.Getenv("ASTRORDER_REDACTION_PROOF")); proofPath != "" {
		_ = os.WriteFile(proofPath, decodedBytes, 0o644)
	}
	img, err := png.Decode(bytes.NewReader(decodedBytes))
	if err != nil {
		t.Fatalf("png decode: %v", err)
	}

	// Verify canvas was extended upward for the opt-in top banner (never covering original page pixels!)
	if img.Bounds().Dy() <= 720 {
		t.Fatalf("expected opt-in banner to extend canvas height above 720, got %d", img.Bounds().Dy())
	}
	stripH := img.Bounds().Dy() - 720

	// Verify pixels inside the company badge (shifted down by stripH) are no longer pure white
	nonWhite := 0
	for y := 142 + stripH; y < 166+stripH; y++ {
		for x := 122; x < 330; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if r != 0xffff || g != 0xffff || b != 0xffff {
				nonWhite++
			}
		}
	}
	if nonWhite < 500 {
		t.Fatalf("expected crisp replacement text pill pixels, got only %d non-white pixels", nonWhite)
	}

	// Verify top Agent notice banner was drawn in the extended strip (y=4..stripH-2)
	bannerDark := 0
	for y := 4; y < stripH-2; y++ {
		for x := 480; x < 800; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if r < 0x4000 && g < 0x4000 && b < 0x5000 {
				bannerDark++
			}
		}
	}
	if bannerDark < 400 {
		t.Fatalf("expected top notification banner in extended strip, got %d dark pixels", bannerDark)
	}
}

func TestRedactionHTTPConfigStatsAndTestAPI(t *testing.T) {
	ctx := context.Background()
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	st := openTestRedactionStore(t)
	pub := &fakePublisher{}
	handlerRaw, err := NewHandler(Options{
		Store:      st,
		Authorizer: testAllowAllAuthorizer{},
		Publisher:  pub,
		NoAutoExec: true,
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	h := handlerRaw.(*Handler)

	// 1. PUT config with custom company terms
	cfgBody := `{
		"enabled": true,
		"scope": "model_only",
		"render_mode": "label",
		"show_banner": true,
		"builtin_rules": {"password_inputs": true, "secrets_and_tokens": true, "vault_secrets": true, "phone": true, "id_card": true, "bank_card": true, "email": true, "private_ip": false},
		"custom_terms": [{"pattern": "内部核心系统", "category": "company", "label": "核心系统", "enabled": true}],
		"site_rules": [{"host_pattern": "oa.corp.local", "selectors": [".salary-col"], "enabled": true}]
	}`
	req := httptest.NewRequest(http.MethodPut, "/api/v1/browser/redaction/config", strings.NewReader(cfgBody))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT config status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 2. GET config reflects saved term
	req = httptest.NewRequest(http.MethodGet, "/api/v1/browser/redaction/config", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "内部核心系统") {
		t.Fatalf("GET config unexpected: %d %s", rec.Code, rec.Body.String())
	}

	// 3. POST /test returns redacted text + live rendered PNG preview
	req = httptest.NewRequest(http.MethodPost, "/api/v1/browser/redaction/test", strings.NewReader(`{"text":"访问 内部核心系统 联系 13800138000"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST test status=%d body=%s", rec.Code, rec.Body.String())
	}
	var testResp struct {
		RedactedText string            `json:"redacted_text"`
		PreviewImage string            `json:"preview_image"`
		Summary      *RedactionSummary `json:"summary"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &testResp); err != nil {
		t.Fatalf("decode test resp: %v", err)
	}
	if !strings.Contains(testResp.RedactedText, "[REDACTED:CORP#1]") || !strings.Contains(testResp.RedactedText, "[REDACTED:PHONE#1]") {
		t.Fatalf("unexpected redacted text: %s", testResp.RedactedText)
	}
	if !strings.HasPrefix(testResp.PreviewImage, "data:image/png;base64,") {
		t.Fatalf("expected PNG data URL preview image, got prefix %.40s", testResp.PreviewImage)
	}

	// 4. Record events & verify Magpie-style stats aggregation (without leaking raw values)
	h.manager.recordAndPublishRedaction(ctx, "local-agy::s1", "browser.screenshot", "screenshot", "https://oa.corp.local/approve", "OA 审批", testResp.Summary)
	h.manager.recordAndPublishRedaction(ctx, "local-codex::s2", "browser.snapshot", "snapshot", "https://oa.corp.local/approve", "OA 审批", &RedactionSummary{Enabled: true})

	req = httptest.NewRequest(http.MethodGet, "/api/v1/browser/redaction/stats?days=7", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET stats status=%d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "13800138000") || strings.Contains(rec.Body.String(), "内部核心系统") {
		t.Fatalf("stats API MUST NOT leak raw unmasked values: %s", rec.Body.String())
	}
	var stats RedactionStatsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &stats); err != nil {
		t.Fatalf("decode stats: %v", err)
	}
	if stats.TotalChecked != 2 || stats.TotalRedacted != 2 || stats.HitRequests != 1 || stats.UniqueValues != 2 || len(stats.DailySeries) != 7 {
		t.Fatalf("unexpected stats counters: %+v", stats)
	}
	if len(stats.ValueGroups) != 2 || len(stats.DomainCards) != 1 || stats.DomainCards[0].Label != "oa.corp.local" {
		t.Fatalf("unexpected groups/domains: groups=%+v domains=%+v", stats.ValueGroups, stats.DomainCards)
	}

	// 5. Clear events
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/browser/redaction/events", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE events status=%d", rec.Code)
	}
	after, err := QueryRedactionStats(ctx, st, DefaultRedactionConfig(), RedactionStatsQuery{Days: 7})
	if err != nil || after.TotalChecked != 0 || after.TotalRedacted != 0 {
		t.Fatalf("expected 0 events after clear: %+v err=%v", after, err)
	}

	// Regression guard: NoAutoExec=true must never overwrite $HOME/.astrorder/redactfs-config.json.
	time.Sleep(150 * time.Millisecond)
	sandboxCfgPath := filepath.Join(fakeHome, ".astrorder", "redactfs-config.json")
	if _, statErr := os.Stat(sandboxCfgPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected NoAutoExec=true PUT not to create %s, got stat err=%v", sandboxCfgPath, statErr)
	}
}

func TestRedactionEventIngestAndLegacyConfigCompat(t *testing.T) {
	st := openTestRedactionStore(t)
	// Verify legacy stored config containing retired "file_sandbox" loads cleanly without error.
	legacyRaw := map[string]any{
		"config_version": 2,
		"enabled":        true,
		"file_sandbox": map[string]any{
			"enabled":           true,
			"readonly_redacted": true,
			"max_file_mb":       30,
		},
	}
	if err := st.SetPreference(context.Background(), redactionConfigPrefKey, legacyRaw, true); err != nil {
		t.Fatalf("seed legacy config: %v", err)
	}
	loadedLegacy := LoadRedactionConfig(context.Background(), st)
	if !loadedLegacy.Enabled {
		t.Fatalf("expected legacy config with retired file_sandbox field to load cleanly")
	}
	pub := &fakePublisher{}
	handlerRaw, err := NewHandler(Options{
		Store:      st,
		Authorizer: testAllowAllAuthorizer{},
		Publisher:  pub,
		NoAutoExec: true,
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	h := handlerRaw.(*Handler)

	evBody := `{
		"agent_id": "redactfs",
		"agent_name": "文档沙箱",
		"channel": "file.sandbox",
		"kind": "office",
		"url": "file:///home/luwei/docs/contract.docx",
		"domain": "docs",
		"title": "contract.docx",
		"hit_count": 4,
		"unique_values": 2,
		"categories": {"人员姓名": 2, "手机号": 2},
		"items": [
			{"placeholder": "脱敏词", "category": "person", "category_group": "custom", "category_label": "人员姓名", "rule_name": "张工", "value_hash": "h1", "value_preview": "张*", "count": 2},
			{"placeholder": "13000001111", "category": "phone", "category_group": "pii", "category_label": "手机号", "rule_name": "手机号", "value_hash": "h2", "value_preview": "138****5678", "count": 2}
		]
	}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/browser/redaction/events", strings.NewReader(evBody))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /events status=%d body=%s", rec.Code, rec.Body.String())
	}

	statsReq := httptest.NewRequest(http.MethodGet, "/api/v1/browser/redaction/stats?days=7", nil)
	statsRec := httptest.NewRecorder()
	h.ServeHTTP(statsRec, statsReq)
	if statsRec.Code != http.StatusOK {
		t.Fatalf("GET /stats status=%d", statsRec.Code)
	}
	var stats RedactionStatsResponse
	if err := json.Unmarshal(statsRec.Body.Bytes(), &stats); err != nil {
		t.Fatalf("decode stats: %v", err)
	}
	if stats.FileHits != 4 || stats.TotalRedacted != 4 {
		t.Fatalf("expected file_hits=4 total_redacted=4, got %+v", stats)
	}
	foundTarget := false
	for _, tgt := range stats.FlowTargets {
		if tgt.ID == "file.sandbox" && tgt.Label == "历史文档沙箱（已下线）" && tgt.Hits == 4 {
			foundTarget = true
		}
	}
	if !foundTarget {
		t.Fatalf("expected file.sandbox -> 历史文档沙箱（已下线） read-only legacy label, got %+v", stats.FlowTargets)
	}

	// Empty channel/agent_name must NOT fall back to retired file.sandbox / 文档沙箱.
	emptyBody := `{
		"url": "https://erp.example.com/orders",
		"title": "订单列表",
		"hit_count": 2,
		"unique_values": 1,
		"items": [
			{"placeholder": "13000001111", "category": "phone", "category_group": "pii", "category_label": "手机号", "rule_name": "手机号", "value_hash": "h3", "value_preview": "138****9999", "count": 2}
		]
	}`
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/browser/redaction/events", strings.NewReader(emptyBody))
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("POST /events (empty defaults) status=%d body=%s", rec2.Code, rec2.Body.String())
	}
	statsReq2 := httptest.NewRequest(http.MethodGet, "/api/v1/browser/redaction/stats?days=7", nil)
	statsRec2 := httptest.NewRecorder()
	h.ServeHTTP(statsRec2, statsReq2)
	var stats2 RedactionStatsResponse
	if err := json.Unmarshal(statsRec2.Body.Bytes(), &stats2); err != nil {
		t.Fatalf("decode stats2: %v", err)
	}
	foundExternal := false
	for _, tgt := range stats2.FlowTargets {
		if tgt.ID == "browser.external" && tgt.Label == "外部通道" && tgt.Hits == 2 {
			foundExternal = true
		}
	}
	if !foundExternal {
		t.Fatalf("expected empty-channel event to fall back to browser.external -> 外部通道, got %+v", stats2.FlowTargets)
	}
	foundUnknownAgent := false
	for _, ev := range stats2.Events {
		if ev.Channel == "browser.external" && ev.AgentName == "未知来源" {
			foundUnknownAgent = true
		}
	}
	if !foundUnknownAgent {
		t.Fatalf("expected empty agent_name to default to 未知来源, got events=%+v", stats2.Events)
	}
}
