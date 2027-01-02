package noosphere

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
)

func TestStudyInterpreter(t *testing.T) {
	ctx := context.Background()
	for _, test := range []struct{ kind, program, input, want string }{
		{"formula", "(x-y)/y*100", "120,100", "20"},
		{"formula", "-x + 2*y", "-3,4", "11"},
		{"extract", `[0-9]+(?:\.[0-9]+)?`, "合计 126.50 元", "126.50"},
	} {
		got, err := runPrototype(ctx, test.kind, test.program, test.input)
		if err != nil || got != test.want {
			t.Fatal(test, got, err)
		}
		t.Logf("%s %q -> %q", test.kind, test.input, got)
	}
	for _, bad := range []string{`os.Getenv("HOME")`, `read("../other")`, `net.Dial("tcp","host")`, `go run()`, `x/0`, `x[1]`, `1e99999`, `func()int{return 1}()`, strings.Repeat("- ", 30) + "x", strings.Repeat("1", 257)} {
		if _, err := runPrototype(ctx, "formula", bad, "12,1"); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, kind := range []string{"source", "html", "sh", "python", "command"} {
		if _, err := runPrototype(ctx, kind, "x", "1"); err == nil {
			t.Error(kind)
		}
	}
	if _, err := runPrototype(ctx, "extract", ".*", strings.Repeat("x", 1025)); err == nil {
		t.Fatal("oversize input")
	}
	p := studyProposal{Kind: "formula", Method: "差值", Limits: "测试", Program: "x-y", Cases: []studyCase{{Input: new("3,2"), Want: new("2")}}}
	if status, results, err := p.verify(ctx, false, false); err != nil || status != "未授权实验 · 未执行" || results != nil {
		t.Fatal(status, results, err)
	}
	if status, results, err := p.verify(ctx, true, false); err != nil || status != "样例失败" || results[0] != "1" {
		t.Fatal(status, results, err)
	}
	missing := studyProposal{Kind: "extract", Method: "提取", Limits: "测试", Program: "x", Cases: []studyCase{{Input: new("abc")}}}
	if _, _, err := missing.verify(ctx, true, false); err == nil {
		t.Fatal("missing expectation must not count as a passing negative case")
	}
	for _, kind := range []string{"note", "source"} {
		work := studyProposal{Kind: kind, Method: "记录", Limits: "未验证"}
		if kind == "source" {
			work.Program = "<script>throw Error()</script>"
		}
		if _, results, err := work.verify(ctx, true, false); err != nil || results != nil {
			t.Fatal(kind, results, err)
		}
	}
	// Native Agent may submit real executed prototypes/experiments; plain HTTP models cannot spoof them.
	exp := studyProposal{Kind: "experiment", Method: "实测脚本验证", Limits: "仅针对合成数据", Program: "python3 check.py", Output: "PASS 6/6"}
	if _, _, err := exp.verify(ctx, true, false); err == nil {
		t.Fatal("plain HTTP model must not be allowed to submit kind=experiment")
	}
	if status, results, err := exp.verify(ctx, false, true); err != nil || status != "Agent 实测验证" || results != nil {
		t.Fatalf("native agent experiment failed: status=%q results=%v err=%v", status, results, err)
	}
	srcVerified := studyProposal{Kind: "source", Method: "静态校验器", Limits: "未覆盖动态文案", Program: "func check() {}", Output: "ok"}
	if _, _, err := srcVerified.verify(ctx, true, false); err == nil {
		t.Fatal("plain HTTP model must not attach output to source")
	}
	if status, _, err := srcVerified.verify(ctx, false, true); err != nil || status != "源码原型 · Agent 已验" {
		t.Fatalf("native agent source+output failed: status=%q err=%v", status, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := p.verify(cancelled, true, false); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestStudyPublicSources(t *testing.T) {
	for _, addr := range []string{"::1", "::ffff:127.0.0.1", "169.254.169.254", "10.0.0.1", "100.64.0.1", "198.18.0.1", "fc00::1", "64:ff9b::7f00:1", "2002:7f00:1::"} {
		if publicStudyIP(netip.MustParseAddr(addr)) {
			t.Errorf("accepted %s", addr)
		}
	}
	if !publicStudyIP(netip.MustParseAddr("8.8.8.8")) || !publicStudyIP(netip.MustParseAddr("2606:4700:4700::1111")) {
		t.Fatal("public IP rejected")
	}
	for _, raw := range []string{"file:///tmp", "https://127.0.0.1/a", "http://go.dev/doc/", "https://go.dev.example.com/doc/", "https://go.dev:444/doc/", "https://go.dev/doc/?q=text", "https://user@go.dev/doc/", "https://go.dev/doc/#secret", "https://go.dev/%0a"} {
		if _, err := studyURL(raw); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	if _, err := studyURL("https://go.dev/doc/"); err != nil {
		t.Fatal(err)
	}
	got, err := studyPageText("text/html; charset=utf-8", strings.NewReader("<nav>skip</nav><script>skip</script><main>公开资料 &amp; 记录</main>"))
	if err != nil || got != "公开资料 & 记录" {
		t.Fatal(got, err)
	}
	if _, err := studyPageText("application/octet-stream", strings.NewReader("binary")); err == nil {
		t.Fatal("binary accepted")
	}
}

func TestStudySearchEvidence(t *testing.T) {
	pages := searchHits(mdnIndex, `{"documents":[{"title":"external","mdn_url":"https://example.org/"},{"title":"escape","mdn_url":"/en-US/docs/%2e%2e/x"},{"title":"MDN","mdn_url":"/en-US/docs/Glossary/HTTP"}]}`)
	pages = append(pages, searchHits(wikiZH, `{"pages":[{"title":"bad","key":"../x"},{"title":"bad","key":"Special:Login"},{"title":"bad","key":"A?query"},{"title":"百科","key":"超文本传输协议"}]}`)...)
	if len(pages) != 2 || pages[0].URL != "https://developer.mozilla.org/en-US/docs/Glossary/HTTP" || !strings.HasPrefix(pages[1].URL, "https://zh.wikipedia.org/wiki/%") {
		t.Fatal(pages)
	}
	if readSelection(context.Background(), pages, []int{1, 1}) != nil || readSelection(context.Background(), pages, []int{1, 3}) != nil {
		t.Fatal("invalid selection")
	}
	pages[0].Excerpt, pages[1].Excerpt = "The HyperText Transfer Protocol", "超文本传输协议是应用层协议。"
	var answer researchAnswer
	if err := json.Unmarshal([]byte(`{"findings":[{"source":2,"claim":"层次","quote":"超文本传输协议是应用层协议"},{"source":1,"claim":"名称","quote":"HyperText Transfer Protocol"}],"conclusion":"暂时判断","limits":"示例"}`), &answer); err != nil {
		t.Fatal(err)
	}
	out, err := answer.note(pages, 123)
	if err != nil || len(out.references) != 2 || out.references[0].URL != pages[1].URL || out.references[1].Fetched != 123 || !strings.Contains(out.Work.Method, "层次 [1]\n名称 [2]") {
		t.Fatal(out, err)
	}
	answer.Conclusion = "捏造 [3]"
	if _, err := answer.note(pages, 123); err == nil {
		t.Fatal("accepted invented citation")
	}
	answer.Conclusion = "暂时判断"
	answer.Findings[1].Quote = "这段话不在网页原文里"
	if _, err := answer.note(pages, 123); err == nil {
		t.Fatal("accepted invented quote")
	}
}

func TestStudyLifecycle(t *testing.T) {
	ctx := context.Background()
	st, dir := openTestStore(t), t.TempDir()
	now := time.Date(2026, 1, 2, 10, 0, 0, 0, time.Local)
	opts := Options{Store: st, DataDir: dir, Now: func() time.Time { return now }, Authorizer: allowAllAuth{}}
	h := NewHandler(opts)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		raw, _ := io.ReadAll(req.Body)
		if !strings.Contains(string(raw), "价差") || !strings.Contains(string(raw), "书房已开启") || strings.Contains(string(raw), "never-send") {
			t.Error("unexpected study context")
		}
		answer := `{"topic":"价差","draft":"已成功","work":{"kind":"formula","method":"比较两次报价的变化率","limits":"原价不能是零","program":"(x-y)/y*100","cases":[{"input":"125,100","want":"25"},{"input":"95,100","want":"-5"}]}}`
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": answer}}}})
	}))
	defer srv.Close()
	if _, err := aiprovider.SaveConfig(ctx, st, aiprovider.Config{DefaultProviderID: "local", DefaultModel: "small", Providers: []aiprovider.Provider{{ID: "local", Name: "本地", Protocol: "openai", Enabled: true, Models: []string{"small"}, BaseURL: srv.URL + "/v1"}}}); err != nil {
		t.Fatal(err)
	}
	realm, err := h.repo.UpsertRealm(ctx, Realm{ID: "realm_prices", Name: "报价", Isolation: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.SaveIdentity(ctx, Identity{OwnerName: "never-send"}); err != nil {
		t.Fatal(err)
	}
	view := func() selfSession { t.Helper(); return selfRequest(t, h, "", 200) }
	action := func(payload string, status int) selfSession {
		t.Helper()
		return selfRequest(t, h, fmt.Sprintf(`{"revision":%d,`, view().Revision)+payload+"}", status)
	}
	s := action(`"action":"initialize","realm_ids":["realm_prices"]`, 200)
	action(`"action":"allow_study"`, 400)
	action(fmt.Sprintf(`"action":"enable","unmetered":true,"daily_limit":3,"preview":%q`, s.Preview), 200)
	action(`"action":"allow_experiments"`, 400)
	action(`"action":"allow_study"`, 200)
	action(`"action":"allow_experiments"`, 200)
	s = action(`"action":"remember","realm_id":"realm_prices","topic":"价差","hours":24`, 200)
	research := fmt.Sprintf(`"action":"research","topic_id":%q`, s.Activity.Topics[0].ID)
	search := fmt.Sprintf(`"action":"search","topic_id":%q,"public_query":`, s.Activity.Topics[0].ID)
	for _, q := range []string{"", "never-send", "API key xxx", "192.168.1.2", "HTTP&x=y", "a@example.com"} {
		action(search+fmt.Sprintf("%q", q), 400)
	}
	action(search+`"HTTP","page":"https://go.dev/doc/"`, 400)
	grant := action(search+`"HTTP"`, 200).Activity.Topics[0]
	if grant.PublicQuery != "HTTP" || grant.AgentSession == "" || !grant.Research || calls.Load() != 0 {
		t.Fatal(grant)
	}
	a := selfAttention{Rate: 1, selfActivity: selfActivity{Topics: []selfTopic{grant}, Limit: 2, Used: 1}}
	if _, idx := a.choose(now.Unix(), ""); idx != -1 {
		t.Fatal("search without two slots")
	}
	a.Used = 0
	if _, idx := a.choose(now.Unix(), ""); idx != 0 {
		t.Fatal("expected due public research")
	}
	cleared := action(fmt.Sprintf(`"action":"stop_research","topic_id":%q`, grant.ID), 200).Activity.Topics[0]
	if cleared.PublicQuery != "" || cleared.AgentSession != "" || cleared.Research || !cleared.User {
		t.Fatal(cleared)
	}
	action(research+`,"page":"http://localhost/private"`, 400)
	action(research+`,"page":"https://go.dev/doc/"`, 200)
	stopped := action(fmt.Sprintf(`"action":"stop_research","topic_id":%q`, s.Activity.Topics[0].ID), 200)
	if topic := stopped.Activity.Topics[0]; topic.Page != "" || topic.Research || !topic.NoStudy || !topic.User {
		t.Fatal("stop must revoke the page but keep the request")
	}
	action(research, 200)
	if err := h.tickSelf(ctx, now); err != nil {
		t.Fatal(err)
	}
	s = view()
	if len(s.Books) != 1 || s.Activity.Used != 1 || calls.Load() != 1 || s.Books[0].Status != "样例通过" {
		t.Fatalf("%+v %+v", s.Books, s.Activity)
	}
	book := s.Books[0]
	path := filepath.Join(dir, "noosphere-self", "study", book.ID+".json")
	raw, err := os.ReadFile(path)
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(raw)) != book.Hash {
		t.Fatal(err)
	}
	action(`"action":"rotate"`, 200)
	h = NewHandler(opts)
	request := func(id, body string, status int) string {
		t.Helper()
		method := http.MethodGet
		if body != "" {
			method = http.MethodPost
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, BasePath+"/self/artifacts/"+id, strings.NewReader(body)))
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	request("../AGENTS.md", "", 404)
	if got := request(book.ID, "", 200); got != string(raw) {
		t.Fatal("export differs from verified file")
	}
	if got := request(book.ID, `{"input":"160,100"}`, 200); !strings.Contains(got, `"60"`) {
		t.Fatal(got)
	}
	request(book.ID, `{"input":"1,2","program":"x"}`, 400)
	h.isEnabledFn = func(context.Context) bool { return false }
	request(book.ID, `{"input":"1,2"}`, 403)
	h.isEnabledFn = nil
	prior, err := h.repo.loadSelf(ctx)
	if err != nil {
		t.Fatal(err)
	}
	action(`"action":"stop_experiments"`, 200)
	if err := h.repo.finishStudy(ctx, &prior, selfThought{Work: &studyProposal{Method: "过期结果", Limits: "测试", Kind: "note"}}, 0, now); !errors.Is(err, errSelfConflict) {
		t.Fatal("accepted stale turn", err)
	}
	if len(view().Books) != 1 {
		t.Fatal("late result changed shelf")
	}
	request(book.ID, `{"input":"1,2"}`, 403)
	realm.Isolation = "strict"
	if _, err := h.repo.UpsertRealm(ctx, realm); err != nil {
		t.Fatal(err)
	}
	request(book.ID, "", 404)
	if len(view().Books) != 0 {
		t.Fatal("scope revoked but visible")
	}
	realm.Isolation = "shared"
	if _, err := h.repo.UpsertRealm(ctx, realm); err != nil {
		t.Fatal(err)
	}
	keep := fmt.Sprintf(`"action":"keep_artifact","artifact_id":%q`, book.ID)
	remove := fmt.Sprintf(`"action":"delete_artifact","artifact_id":%q`, book.ID)
	action(keep, 200)
	action(remove, 400)
	action(keep, 200)
	if err := os.Rename(path, path+".original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Base(path)+".original", path); err == nil {
		request(book.ID, "", 409)
		action(remove, 409)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(path+".original", path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	request(book.ID, "", 409)
	action(remove, 409)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	action(remove, 200)
	request(book.ID, "", 404)
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatal("preview or local replay called the model")
	}
}
