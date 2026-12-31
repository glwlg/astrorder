package state

import (
	"strings"
	"testing"

	"astrorder.dev/mygo/internal/api"
)

func TestPickerMentionBotsCJKAndFiltering(t *testing.T) {
	sources := PickerSources{
		Bots: []api.BotSummary{
			{ID: "b1", Slug: "code-reviewer", Name: "代码审查官", Description: "自动审查 PR 与安全漏洞"},
			{ID: "b2", Slug: "ops-helper", Name: "运维助手", Description: "排查集群与日志告警"},
		},
		Files: []api.FileTreeEntry{
			{Name: "store.go", Path: "internal/state/store.go"},
		},
	}

	p := NewPickerState()

	// 1. Plain "@" shows Specialist Bots right at the top, followed by system mentions & files.
	p.UpdateFromInput("@", sources)
	if !p.Open || p.Mode != PickerMention {
		t.Fatalf("expected @ picker open in mention mode, got open=%v mode=%q", p.Open, p.Mode)
	}
	if len(p.Items) < 5 || p.Items[0].Name != "@Bot:code-reviewer" || p.Items[0].Category != "Bot" || p.Items[1].Name != "@Bot:ops-helper" {
		t.Fatalf("expected Specialist Bots at top of @ picker, got: %+v", p.Items)
	}

	// 2. CJK-adjacent "@bot" matches all bots cleanly (1:1 ChatComposer.tsx).
	p.UpdateFromInput("帮我叫@bot", sources)
	if !p.Open || p.Mode != PickerMention || len(p.Items) != 2 {
		t.Fatalf("CJK-adjacent @bot failed: open=%v mode=%q items=%+v", p.Open, p.Mode, p.Items)
	}
	applied, handled, chosen := p.HandleKey("Enter", "帮我叫@bot")
	if !handled || chosen == nil || applied != "帮我叫@Bot:code-reviewer " {
		t.Fatalf("Apply bot mention = (%q, %v, %+v), want %q", applied, handled, chosen, "帮我叫@Bot:code-reviewer ")
	}

	// 3. Chinese name search matches specific bot ("让@运维").
	p.UpdateFromInput("让@运维", sources)
	if !p.Open || len(p.Items) != 1 || p.Items[0].InsertText != "@Bot:ops-helper " {
		t.Fatalf("Chinese bot name filter failed: %+v", p.Items)
	}

	// 4. Email addresses must NOT trigger the @ mention picker.
	p.UpdateFromInput("contact alice@example.com", sources)
	if p.Open {
		t.Fatalf("email address must not open mention picker, got items=%+v", p.Items)
	}

	// 5. English aliases for system mentions work (@stars, @browser, @blackboard).
	p.UpdateFromInput("@stars", sources)
	if !p.Open || len(p.Items) == 0 || p.Items[0].InsertText != "@群星 " {
		t.Fatalf("@stars alias failed: %+v", p.Items)
	}
	p.UpdateFromInput("@browser", sources)
	if !p.Open || len(p.Items) == 0 || p.Items[0].InsertText != "@浏览器 " {
		t.Fatalf("@browser alias failed: %+v", p.Items)
	}
}

func TestExpandSystemMentionsBotsAndSystemDirectives(t *testing.T) {
	// Plain text stays untouched.
	if got := ExpandSystemMentions("普通消息 without mentions", "codex::s1"); got != "普通消息 without mentions" {
		t.Fatalf("plain text modified: %q", got)
	}

	// @Bot:<slug> (including CJK-adjacent + dedup + case-insensitive) expands to CLI dispatch directive.
	got := ExpandSystemMentions("帮我叫@Bot:code-reviewer 和 @bot:ops-helper 一起看，再提醒@Bot:code-reviewer", "codex::s1")
	for _, want := range []string{
		"【星序 · Bot 派单指令（目标 Bot：code-reviewer, ops-helper）】",
		"aoa bots invoke --bot code-reviewer",
		"aoa sessions read --key",
		"----------------------------------------",
		"帮我叫@Bot:code-reviewer",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("expanded bot mention missing %q:\n%s", want, got)
		}
	}

	// Email must not be treated as a bot mention.
	if slugs := ExtractBotMentionSlugs("send to test@Bot:nope"); len(slugs) != 0 {
		t.Fatalf("expected no bot slugs in email-like string, got %v", slugs)
	}

	// @黑板 and @浏览器 expand with session scope.
	bb := ExpandSystemMentions("把方案写入 @黑板 [架构规范]", "codex::s99")
	if !strings.Contains(bb, "invoke blackboard.set") || !strings.Contains(bb, "codex::s99") || !strings.Contains(bb, "ArchitectureFlow") {
		t.Fatalf("unexpected blackboard expansion:\n%s", bb)
	}
	br := ExpandSystemMentions("@browser 查天气", "group::g1")
	if !strings.Contains(br, "invoke browser.run --input-file") || !strings.Contains(br, "当前共享作用域“group::g1”") {
		t.Fatalf("unexpected browser expansion:\n%s", br)
	}

	// ComposeOutgoingText combines session refs + expanded @Bot directive.
	combined := ComposeOutgoingText("@Bot:ops-helper 查日志", []ComposerSessionRef{{Key: "codex::s2", Title: "告警排查"}}, "codex::s1")
	if !strings.Contains(combined, "星序会话引用：") || !strings.Contains(combined, "告警排查 (codex::s2)") || !strings.Contains(combined, "aoa bots invoke --bot ops-helper") {
		t.Fatalf("unexpected ComposeOutgoingText:\n%s", combined)
	}
}
