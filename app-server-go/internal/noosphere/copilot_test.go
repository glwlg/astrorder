package noosphere

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"astrorder.dev/app-server/internal/browser"
	"astrorder.dev/app-server/internal/modelgateway"
	"astrorder.dev/app-server/internal/store"
)

func TestMeetingCopilotNoFalseRedlinesOnDataGovernance(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(t.TempDir() + "/test.sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var mu sync.Mutex
	var nextAnswers map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ans := nextAnswers
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"answers": ans})
	}))
	t.Cleanup(srv.Close)

	h := NewHandler(Options{Store: st, DataDir: t.TempDir(), HTTPClient: srv.Client()})
	for _, p := range []Principle{
		{ID: "pri_code", RealmID: "realm_work", Category: "redline", Active: true, Title: "严禁未经询问生成兜底代码与伪造真实数据", Statement: "代码严禁伪造数据或静默生成假兜底逻辑"},
		{ID: "pri_win", RealmID: "realm_work", Category: "redline", Active: true, Title: "Windows 后台子进程严格无窗口静默，安装包须保全用户数据与入口", Statement: "Windows 安装包目录保全用户数据"},
		{ID: "pri_gh", RealmID: "realm_work", Category: "redline", Active: true, Title: "公开仓库脱敏与禁用远程 GitHub 写操作技能", Statement: "GitHub 公开仓库必须脱敏"},
	} {
		if _, err := h.repo.UpsertPrinciple(ctx, p); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Real data-governance utterances from live meeting must produce ZERO redline alerts
	for i, line := range []string{
		"是企业了，这企业现在按照我们主数据标准，因为这个统计系统需要统一口径",
		"就是我们的目录上是分到五大，现在是五大六大主题，相当于目录分类",
		"数据，下面不用及提前上报数据。",
	} {
		resp, err := h.repo.EvaluateMeetingUtterance(ctx, MeetingCoPilotRequest{
			MeetingID: "mtg_dg_1", RealmID: "realm_work", Speaker: "参会人", Text: line, Seconds: 10 + i*10,
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range resp.Whispers {
			if w.Kind == "redline_alert" {
				t.Fatalf("unexpected false redline alert on %q: %+v", line, w)
			}
		}
	}

	// 2. Configure System-1 decision model: false_positive suppresses even when phrase appears in negation
	if _, err := modelgateway.SaveGatewayConfig(ctx, st, map[string]any{
		"gateway_type": "magpie", "inference_url": srv.URL + "/v1", "api_key": "sk-test",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPreference(ctx, browser.JevConfigPreference, browser.JevConfig{
		Mode: "gateway", Model: "google/gemini-decision-2",
	}, false); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	nextAnswers = map[string]any{
		"is_real_redline":   map[string]any{"choice": "false_positive", "confidence": 0.96},
		"matched_principle": map[string]any{"choice": "none", "confidence": 0.99},
	}
	mu.Unlock()
	resp, err := h.repo.EvaluateMeetingUtterance(ctx, MeetingCoPilotRequest{
		MeetingID: "mtg_dg_1", RealmID: "realm_work", Speaker: "参会人", Text: "按规范肯定不能跳过评审直接上生产", Seconds: 60,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range resp.Whispers {
		if w.Kind == "redline_alert" {
			t.Fatalf("expected decision false_positive to suppress alert, got %+v", w)
		}
	}

	// 3. Real violation with matched_principle=none uses generic headline (never forces coding/Windows/GitHub redline) & dedupes within 5m
	mu.Lock()
	nextAnswers = map[string]any{
		"is_real_redline":   map[string]any{"choice": "real_violation", "confidence": 0.94},
		"matched_principle": map[string]any{"choice": "none", "confidence": 0.95},
	}
	mu.Unlock()
	r1, err := h.repo.EvaluateMeetingUtterance(ctx, MeetingCoPilotRequest{
		MeetingID: "mtg_dg_1", RealmID: "realm_work", Speaker: "参会人", Text: "明天别管规范了直接上生产不做回滚", Seconds: 100,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(r1.Whispers) != 1 || r1.Whispers[0].Kind != "redline_alert" || r1.Whispers[0].Headline != "红线风险提示" {
		t.Fatalf("expected single generic redline alert, got %+v", r1.Whispers)
	}
	if strings.Contains(r1.Whispers[0].Headline, "Windows") || strings.Contains(r1.Whispers[0].Headline, "GitHub") || strings.Contains(r1.Whispers[0].Headline, "兜底代码") {
		t.Fatalf("unrelated coding redline leaked into headline: %q", r1.Whispers[0].Headline)
	}
	// Duplicate within 5 minutes is suppressed
	r2, err := h.repo.EvaluateMeetingUtterance(ctx, MeetingCoPilotRequest{
		MeetingID: "mtg_dg_1", RealmID: "realm_work", Speaker: "参会人", Text: "还是直接上生产不做回滚吧", Seconds: 180,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range r2.Whispers {
		if w.Kind == "redline_alert" {
			t.Fatalf("expected duplicate redline alert within 5m to be deduped, got %+v", w)
		}
	}
}
