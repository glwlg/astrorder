package theme

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestBraunPalettes(t *testing.T) {
	light := Light()
	if light.Dark {
		t.Fatal("Light() should have Dark=false")
	}
	if light.CanvasBg != ui.Hex("#F5F4F0") {
		t.Fatalf("light CanvasBg = %+v, want #F5F4F0", light.CanvasBg)
	}
	if light.SidebarBg != ui.Hex("#ECEAE4") {
		t.Fatalf("light SidebarBg = %+v, want #ECEAE4", light.SidebarBg)
	}
	if light.CardBg != ui.Hex("#FFFFFF") {
		t.Fatalf("light CardBg = %+v, want #FFFFFF", light.CardBg)
	}
	if light.Orange != ui.Hex("#D9531E") {
		t.Fatalf("light Orange = %+v, want #D9531E", light.Orange)
	}
	if light.Emerald != ui.Hex("#2B7A4B") {
		t.Fatalf("light Emerald = %+v, want #2B7A4B", light.Emerald)
	}

	dark := Dark()
	if !dark.Dark {
		t.Fatal("Dark() should have Dark=true")
	}
	if dark.CanvasBg != ui.Hex("#131416") {
		t.Fatalf("dark CanvasBg = %+v, want #131416", dark.CanvasBg)
	}
	if dark.SidebarBg != ui.Hex("#181A1E") {
		t.Fatalf("dark SidebarBg = %+v, want #181A1E", dark.SidebarBg)
	}
	if dark.CardBg != ui.Hex("#1E2025") {
		t.Fatalf("dark CardBg = %+v, want #1E2025", dark.CardBg)
	}

	if For(false) != light || For(true) != dark {
		t.Fatal("For(dark) did not match Light()/Dark()")
	}

	uiLight := UITheme(false)
	uiDark := UITheme(true)
	if uiLight.Dark || !uiDark.Dark {
		t.Fatal("UITheme dark flag mismatch")
	}
	md := MarkdownTheme(light)
	if md == nil || md.CodeBackground != light.CodeBg {
		t.Fatal("MarkdownTheme did not bind CodeBg")
	}
}

func TestReadingWidth(t *testing.T) {
	cases := []struct {
		avail float32
		want  float32
	}{
		{0, 0},
		{32, 0},
		{48, 0},
		{448, 400},
		{1000, 952},
		{1328, 1280},
		{1440, 1280},
		{2560, 1280},
	}
	for _, tc := range cases {
		if got := ReadingWidth(tc.avail); got != tc.want {
			t.Errorf("ReadingWidth(%v) = %v, want %v", tc.avail, got, tc.want)
		}
	}
}

func TestAllEmbeddedSVGIconsParse(t *testing.T) {
	names := IconNames()
	if len(names) < 50 {
		t.Fatalf("expected >= 50 embedded SVG icons, got %d", len(names))
	}
	for _, name := range names {
		svg := Icon(name)
		if svg == nil {
			t.Fatalf("Icon(%q) returned nil", name)
		}
		if unsupported := svg.Unsupported(); len(unsupported) > 0 {
			t.Errorf("SVG %q uses unsupported SVG features: %v", name, unsupported)
		}
		if w, h := ui.ImageSize(svg); w <= 0 || h <= 0 {
			t.Errorf("SVG %q has invalid intrinsic size %vx%v", name, w, h)
		}
	}

	// Verify essential workbench icons & aliases resolve cleanly.
	required := []string{
		"chat", "noosphere", "bot", "tasks", "settings",
		"sidebar-collapse", "sidebar-expand", "search", "folder", "pin",
		"send", "stop", "paperclip", "draft-shelf", "draft-shelf-filled",
		"git-branch", "file-diff", "blackboard", "zoom-in", "zoom-out",
		"approval-auto", "approval-strict", "approval-full",
		"theme-sun", "theme-moon", "activity",
		// aliases
		"ui-search", "ui-pin", "close", "sun", "moon", "draft", "branch", "sidecar",
	}
	for _, key := range required {
		if !HasIcon(key) {
			t.Errorf("required SVG icon or alias %q missing", key)
		}
	}
	if Icon("nonexistent-icon-xyz") != nil {
		t.Error("expected nil for unknown icon name")
	}
}

func TestAllMigratedRasterIconsDecode(t *testing.T) {
	rasters := RasterNames()
	// 5 agent + 2 brand + 6 project glass + 66 Braun ET66 Skeuo ui-* = 79
	if len(rasters) != 79 {
		t.Fatalf("expected 79 embedded raster icons (5 agent + 2 brand + 6 project + 66 ui-*), got %d", len(rasters))
	}
	for _, fname := range rasters {
		bmp := Bitmap(fname)
		if bmp == nil {
			t.Errorf("Bitmap(%q) failed to decode", fname)
			continue
		}
		if w, h := ui.ImageSize(bmp); w <= 0 || h <= 0 {
			t.Errorf("Bitmap(%q) has invalid decoded size %vx%v", fname, w, h)
		}
	}
	if BrandLogo(false) == nil || BrandLogo(true) == nil {
		t.Error("BrandLogo light/dark failed")
	}
	for _, kind := range []string{"antigravity", "codex", "hermes", "grok", "claude"} {
		if AgentBrandBitmap(kind, false) == nil || AgentBrandBitmap(kind, true) == nil {
			t.Errorf("AgentBrandBitmap(%q) returned nil", kind)
		}
	}

	// Verify all 66 Braun ET66 Skeuomorphic icons from frontend/src/components/SkeuoIcon.tsx.
	skeuoIcons := []string{
		"chat", "bot", "inbox", "groups", "monitor", "analytics", "accounts",
		"backups", "digest", "meetings", "compute", "channels", "web-sentinel",
		"learning", "sidebar-collapse", "sidebar-expand", "theme-sun", "theme-moon",
		"settings", "draft-shelf", "draft-shelf-filled", "multi-review",
		"approval-auto", "approval-strict", "approval-full", "search", "history",
		"folder", "terminal", "browser", "database", "brain", "blackboard",
		"git-branch", "graph", "sliders", "plugins", "keyboard", "lightning",
		"globe", "plug", "heartbeat", "desktop", "bell", "bell-slash", "info",
		"home", "sparkle", "play", "stop", "clock", "tasks", "edit", "copy",
		"handoff", "trash", "refresh", "pin", "target", "briefcase",
		"xshell-bridge", "noosphere", "star-person", "star-project", "star-org",
		"star-asset",
	}
	if len(skeuoIcons) != 66 {
		t.Fatalf("expected 66 skeuo icon names, got %d", len(skeuoIcons))
	}
	for _, name := range skeuoIcons {
		b1 := UIIconBitmap(name)
		b2 := UIIconBitmap("ui-" + name)
		b3 := UIIconBitmap("ui-" + name + ".webp")
		if b1 == nil || b2 == nil || b3 == nil {
			t.Errorf("UIIconBitmap failed for %q (plain=%v, ui-=%v, .webp=%v)", name, b1 != nil, b2 != nil, b3 != nil)
			continue
		}
		if b1 != b2 || b2 != b3 {
			t.Errorf("UIIconBitmap(%q) did not hit shared bitmap cache across forms", name)
		}
	}
	if UIIconBitmap("") != nil || UIIconBitmap("nonexistent-skeuo-xyz") != nil {
		t.Error("expected nil for empty/unknown UIIconBitmap")
	}
}

func TestProjectAppearanceCatalogIconsAndColors(t *testing.T) {
	// All 6 glass icons + unprefixed aliases orbit, prism, flower.
	for _, art := range []string{
		"glass-orbit", "glass-prism", "glass-rocket", "glass-layers", "glass-cube", "glass-flower",
		"orbit", "prism", "flower",
	} {
		if ProjectArtBitmap(art) == nil {
			t.Errorf("ProjectArtBitmap(%q) returned nil", art)
		}
	}
	// Vector line icon names rocket, cube, layers must NOT be hijacked by ProjectArtBitmap.
	for _, lineIcon := range []string{"rocket", "cube", "layers", "coffee", "dashboard", "package"} {
		if ProjectArtBitmap(lineIcon) != nil {
			t.Errorf("ProjectArtBitmap(%q) should return nil so vector ProjectIconSVG renders tinted line icon", lineIcon)
		}
	}

	// All 42 LINE_ICONS from frontend/src/components/projectAppearanceCatalog.ts + extra catalog names.
	folderSVG := Icon("folder")
	if folderSVG == nil {
		t.Fatal("folder SVG missing")
	}
	if ProjectIconSVG("folder") != folderSVG {
		t.Error("ProjectIconSVG(\"folder\") should return folder SVG")
	}
	catalogIcons := []string{
		// 41 non-folder LINE_ICONS from projectAppearanceCatalog.ts
		"rocket", "tools", "database", "cloud", "code", "package", "book",
		"bug", "flame", "zap", "star", "heart", "globe", "server", "terminal",
		"lightbulb", "shield", "target", "gear", "coffee", "cube", "diamond",
		"planet", "sparkles", "atom", "brain", "cpu", "network", "git-branch",
		"git-pull-request", "braces", "chart", "activity", "dashboard", "flask",
		"leaf", "flower", "palette", "music", "camera", "puzzle",
		// Additional Lucide/catalog icon names & aliases
		"layers", "briefcase", "video", "wrench", "lock", "key", "compass",
		"bolt", "feather", "box", "flask-conical", "layout-dashboard",
		"orbit", "prism", "settings", "bulb", "world", "chart-line",
	}
	for _, name := range catalogIcons {
		svg := ProjectIconSVG(name)
		if svg == nil {
			t.Errorf("ProjectIconSVG(%q) returned nil", name)
			continue
		}
		if svg == folderSVG {
			t.Errorf("ProjectIconSVG(%q) fell back to plain folder SVG", name)
		}
	}
	if ProjectIconSVG("") != nil || ProjectIconSVG("nonexistent-project-icon-xyz") != nil {
		t.Error("expected nil for empty/unknown ProjectIconSVG")
	}

	// All 30 PROJECT_APPEARANCE_COLORS + zinc + gray in both light and dark themes.
	catalogColors := []string{
		"red", "orange", "amber", "yellow", "lime", "green", "emerald", "teal",
		"cyan", "sky", "blue", "indigo", "violet", "purple", "fuchsia", "pink",
		"rose", "slate", "zinc", "gray",
		"coral", "salmon", "terracotta", "mint", "turquoise", "ocean",
		"periwinkle", "lavender", "grape", "berry", "mulberry", "graphite",
	}
	var zero ui.Color
	for _, col := range catalogColors {
		if ProjectTintColor(col, false) == zero {
			t.Errorf("ProjectTintColor(%q, false) returned zero color", col)
		}
		if ProjectTintColor(col, true) == zero {
			t.Errorf("ProjectTintColor(%q, true) returned zero color", col)
		}
	}
	if ProjectTintColor("#2563eb", false) != ui.Hex("#2563eb") {
		t.Error("ProjectTintColor failed to parse valid raw hex color")
	}
	if ProjectTintColor("", false) != zero || ProjectTintColor("not-a-color", true) != zero {
		t.Error("expected zero color for empty/unknown color name")
	}
}
