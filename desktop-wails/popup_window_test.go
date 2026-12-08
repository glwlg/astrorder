package main

import (
	"context"
	"strings"
	"testing"
)

func TestSanitizePopupPath(t *testing.T) {
	valid := []string{
		"/popout",
		"/popout?id=abc123&title=README.md",
		"  /popout?id=tok-1  ",
	}
	for _, raw := range valid {
		got, err := sanitizePopupPath(raw)
		if err != nil {
			t.Fatalf("sanitizePopupPath(%q) returned unexpected error: %v", raw, err)
		}
		if !strings.HasPrefix(got, "/popout") {
			t.Fatalf("sanitizePopupPath(%q) = %q, expected /popout prefix", raw, got)
		}
	}

	invalid := []string{
		"",
		"   ",
		"/",
		"/chat",
		"/settings",
		"/popout/nested",
		"//evil.example/popout",
		"https://evil.example/popout",
		"javascript:alert(1)",
		"/popout\r\nX-Injected: 1",
	}
	for _, raw := range invalid {
		if got, err := sanitizePopupPath(raw); err == nil {
			t.Fatalf("sanitizePopupPath(%q) unexpectedly succeeded with %q", raw, got)
		}
	}
}

func TestNormalizePopupKeyAndSizeAndTitle(t *testing.T) {
	k1 := normalizePopupKey("file:/workspace/a.md")
	k2 := normalizePopupKey("file:/workspace/a.md")
	k3 := normalizePopupKey("file:/workspace/b.md")
	if k1 != k2 || k1 == k3 || !strings.HasPrefix(k1, "popout-") {
		t.Fatalf("unexpected normalized keys: k1=%q k2=%q k3=%q", k1, k2, k3)
	}
	anon1 := normalizePopupKey("")
	anon2 := normalizePopupKey("  ")
	if anon1 == anon2 || !strings.HasPrefix(anon1, "popout-anon-") {
		t.Fatalf("expected distinct anonymous popup keys, got %q and %q", anon1, anon2)
	}

	if w, h := clampPopupSize(0, 0); w != defaultPopupWidth || h != defaultPopupHeight {
		t.Fatalf("clampPopupSize(0, 0) = (%d, %d), want (%d, %d)", w, h, defaultPopupWidth, defaultPopupHeight)
	}
	if w, h := clampPopupSize(200, 100); w != minPopupWidth || h != minPopupHeight {
		t.Fatalf("clampPopupSize(200, 100) = (%d, %d), want (%d, %d)", w, h, minPopupWidth, minPopupHeight)
	}
	if w, h := clampPopupSize(9999, 9999); w != maxPopupWidth || h != maxPopupHeight {
		t.Fatalf("clampPopupSize(9999, 9999) = (%d, %d), want (%d, %d)", w, h, maxPopupWidth, maxPopupHeight)
	}

	clean, winTitle := formatPopupWindowTitle("  实施关注点.md\n")
	if clean != "实施关注点.md" || winTitle != "实施关注点.md · 星序" {
		t.Fatalf("formatPopupWindowTitle got (%q, %q)", clean, winTitle)
	}
	cleanEmpty, emptyWinTitle := formatPopupWindowTitle("   ")
	if cleanEmpty != "" || emptyWinTitle != "星序" {
		t.Fatalf("formatPopupWindowTitle empty got (%q, %q)", cleanEmpty, emptyWinTitle)
	}
}

func TestOpenPopupWindowGuards(t *testing.T) {
	shell := &ShellService{}
	if err := shell.OpenPopupWindow("doc-1", "/popout?id=1", "README.md", 1180, 820); err == nil {
		t.Fatal("expected error when desktop app is nil")
	}

	d := &DesktopService{shell: shell}
	if err := d.OpenPopupWindow(context.Background(), "doc-1", "/popout?id=1", "README.md", 1180, 820); err == nil {
		t.Fatal("expected error when caller window is unauthorized")
	}
}
