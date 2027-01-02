package theme

import (
	"io/fs"
	"path"
	"sort"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/webp"

	"astrorder.dev/mygo/resources/icons"
)

var (
	svgRegistry   map[string]*ui.SVG
	svgNames      []string
	rasterFiles   map[string]string // canonical lookup key -> embedded path
	rasterNames   []string
	bitmapCacheMu sync.RWMutex
	bitmapCache   = map[string]*ui.Bitmap{}
)

// svgAliases maps common shorthand / legacy ui-* names to canonical SVG keys.
var svgAliases = map[string]string{
	"close":        "x",
	"dismiss":      "x",
	"sun":          "theme-sun",
	"moon":         "theme-moon",
	"draft":        "draft-shelf",
	"draft-filled": "draft-shelf-filled",
	"shield-check": "approval-auto",
	"shield-alert": "approval-strict",
	"shield-off":   "approval-full",
	"warning":      "alert-triangle",
	"branch":       "git-branch",
	"diff":         "file-diff",
	"files":        "folder",
	"changes":      "file-diff",
	"paper-plane":  "send",
	"attach":       "paperclip",
	"more":         "more-horizontal",
	"dots":         "more-horizontal",
	"sidecar":      "panel-right",
	"sidecar-open": "panel-right-close",
	"goal":         "target",
	"perf":         "activity",
	"hud":          "activity",
	"dashboard":    "layout-dashboard",
	"flask":        "flask-conical",
	"zap":          "bolt",
	"gear":         "settings",
	"chart":        "chart-line",
	"trending-up":  "chart-line",
	"bulb":         "lightbulb",
	"world":        "globe",
	"tool":         "wrench",
	"book-open":    "book",
}

// projectIconSVGAliases maps all saved project custom icon IDs from
// frontend/src/components/projectAppearanceCatalog.ts and Lucide/Tabler aliases
// to canonical embedded SVG keys.
var projectIconSVGAliases = map[string]string{
	"folder":           "folder",
	"folder-open":      "folder-open",
	"rocket":           "rocket",
	"tools":            "tools",
	"tool":             "wrench",
	"wrench":           "wrench",
	"database":         "database",
	"cloud":            "cloud",
	"code":             "code",
	"package":          "package",
	"book":             "book",
	"book-open":        "book",
	"bug":              "bug",
	"flame":            "flame",
	"zap":              "bolt",
	"bolt":             "bolt",
	"lightning":        "lightning",
	"star":             "star",
	"heart":            "heart",
	"globe":            "globe",
	"world":            "globe",
	"server":           "server",
	"terminal":         "terminal",
	"lightbulb":        "lightbulb",
	"bulb":             "lightbulb",
	"shield":           "shield",
	"target":           "target",
	"gear":             "settings",
	"settings":         "settings",
	"coffee":           "coffee",
	"cube":             "cube",
	"box":              "box",
	"diamond":          "diamond",
	"planet":           "planet",
	"sparkles":         "sparkles",
	"sparkle":          "sparkle",
	"atom":             "atom",
	"brain":            "brain",
	"cpu":              "cpu",
	"network":          "network",
	"git-branch":       "git-branch",
	"git-pull-request": "git-pull-request",
	"braces":           "braces",
	"chart":            "chart-line",
	"chart-line":       "chart-line",
	"trending-up":      "chart-line",
	"activity":         "activity",
	"dashboard":        "layout-dashboard",
	"layout-dashboard": "layout-dashboard",
	"flask":            "flask-conical",
	"flask-conical":    "flask-conical",
	"leaf":             "leaf",
	"flower":           "flower",
	"palette":          "palette",
	"music":            "music",
	"video":            "video",
	"camera":           "camera",
	"puzzle":           "puzzle",
	"layers":           "layers",
	"briefcase":        "briefcase",
	"lock":             "lock",
	"key":              "key",
	"compass":          "compass",
	"feather":          "feather",
	"orbit":            "orbit",
	"prism":            "prism",
}

func init() {
	svgRegistry = make(map[string]*ui.SVG)
	entries, err := fs.ReadDir(icons.FS, "svg")
	if err != nil {
		panic("theme: failed to read embedded svg icons: " + err.Error())
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".svg") {
			continue
		}
		raw, err := icons.FS.ReadFile(path.Join("svg", entry.Name()))
		if err != nil {
			panic("theme: failed to read embedded svg " + entry.Name() + ": " + err.Error())
		}
		name := strings.TrimSuffix(entry.Name(), ".svg")
		// Parse every embedded SVG once at startup via ui.MustParseSVG.
		svgRegistry[name] = ui.MustParseSVG(raw)
		svgNames = append(svgNames, name)
	}
	sort.Strings(svgNames)

	rasterFiles = make(map[string]string)
	if rEntries, rErr := fs.ReadDir(icons.FS, "raster"); rErr == nil {
		for _, entry := range rEntries {
			if entry.IsDir() {
				continue
			}
			fname := entry.Name()
			full := path.Join("raster", fname)
			rasterFiles[strings.ToLower(fname)] = full
			stem := strings.TrimSuffix(strings.ToLower(fname), path.Ext(fname))
			rasterFiles[stem] = full
			rasterNames = append(rasterNames, fname)
		}
		sort.Strings(rasterNames)
	}
}

func normalizeSVGKey(name string) string {
	k := strings.ToLower(strings.TrimSpace(name))
	k = strings.TrimSuffix(k, ".svg")
	k = strings.TrimPrefix(k, "ui-")
	if alias, ok := svgAliases[k]; ok {
		return alias
	}
	return k
}

// Icon returns the pre-parsed *ui.SVG for name (accepting canonical names,
// "ui-" prefixed names, or common aliases). Returns nil if not registered.
func Icon(name string) *ui.SVG {
	if name == "" {
		return nil
	}
	return svgRegistry[normalizeSVGKey(name)]
}

// HasIcon reports whether an SVG icon exists for name.
func HasIcon(name string) bool {
	return Icon(name) != nil
}

// IconNames returns the sorted list of all canonical embedded SVG icon names.
func IconNames() []string {
	out := make([]string, len(svgNames))
	copy(out, svgNames)
	return out
}

// RasterNames returns the sorted list of all migrated raster icon filenames.
func RasterNames() []string {
	out := make([]string, len(rasterNames))
	copy(out, rasterNames)
	return out
}

// Bitmap decodes and caches an embedded Astrorder raster icon
// (accepting either full filename e.g. "brand-logo.png" or stem "brand-logo").
func Bitmap(name string) *ui.Bitmap {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		return nil
	}
	embeddedPath, ok := rasterFiles[key]
	if !ok {
		return nil
	}
	bitmapCacheMu.RLock()
	if bmp, cached := bitmapCache[embeddedPath]; cached {
		bitmapCacheMu.RUnlock()
		return bmp
	}
	bitmapCacheMu.RUnlock()

	raw, err := icons.FS.ReadFile(embeddedPath)
	if err != nil || len(raw) == 0 {
		return nil
	}
	bmp, err := ui.DecodeBitmap(raw)
	if err != nil {
		bmp = nil
	}
	bitmapCacheMu.Lock()
	bitmapCache[embeddedPath] = bmp
	bitmapCacheMu.Unlock()
	return bmp
}

// BrandLogo returns the Astrorder brand mark bitmap for Light or Dark mode.
func BrandLogo(dark bool) *ui.Bitmap {
	if dark {
		if bmp := Bitmap("brand-logo-dark.png"); bmp != nil {
			return bmp
		}
	}
	return Bitmap("brand-logo.png")
}

// AgentBrandBitmap returns the brand bitmap for an agent kind (Antigravity, Codex, Hermes, Grok, Claude).
func AgentBrandBitmap(kind string, dark bool) *ui.Bitmap {
	k := strings.ToLower(strings.TrimSpace(kind))
	switch {
	case strings.Contains(k, "antigravity") || strings.Contains(k, "agy"):
		return Bitmap("agent-antigravity.png")
	case strings.Contains(k, "codex") || strings.Contains(k, "openai"):
		if dark {
			return Bitmap("agent-codex-dark.png")
		}
		return Bitmap("agent-codex-light.png")
	case strings.Contains(k, "hermes"):
		return Bitmap("agent-hermes.png")
	case strings.Contains(k, "grok"):
		return Bitmap("agent-grok.png")
	case strings.Contains(k, "claude"):
		return Bitmap("ui-bot.webp")
	default:
		return BrandLogo(dark)
	}
}

// ProjectArtBitmap returns the skeuomorphic 3D glass project icon if configured.
// Supports all 6 canonical glass-* IDs plus unprefixed aliases (orbit, prism, flower)
// without colliding with tinted vector line icons (rocket, cube, layers).
func ProjectArtBitmap(iconName string) *ui.Bitmap {
	switch strings.ToLower(strings.TrimSpace(iconName)) {
	case "glass-orbit", "orbit":
		return Bitmap("project-orbit.webp")
	case "glass-prism", "prism":
		return Bitmap("project-prism.webp")
	case "glass-rocket":
		return Bitmap("project-rocket.webp")
	case "glass-layers":
		return Bitmap("project-layers.webp")
	case "glass-cube":
		return Bitmap("project-cube.webp")
	case "glass-flower", "flower":
		return Bitmap("project-flower.webp")
	default:
		return nil
	}
}

// ProjectIconSVG returns the crisp vector *ui.SVG for any saved project custom icon
// from projectAppearanceCatalog.ts (and Lucide/Tabler icon aliases).
// Returns nil if iconName is empty or unknown.
func ProjectIconSVG(iconName string) *ui.SVG {
	k := strings.ToLower(strings.TrimSpace(iconName))
	if k == "" {
		return nil
	}
	k = strings.TrimSuffix(k, ".svg")
	k = strings.TrimPrefix(k, "glass-")
	if canonical, ok := projectIconSVGAliases[k]; ok {
		if svg := svgRegistry[canonical]; svg != nil {
			return svg
		}
	}
	return Icon(k)
}

// UIIconBitmap returns a Braun ET66 skeuomorphic ui-*.webp icon bitmap
// accepting short names (e.g. "chat", "web-sentinel"), "ui-" prefixed names
// ("ui-chat"), or ".webp" suffixed names ("chat.webp", "ui-chat.webp").
func UIIconBitmap(name string) *ui.Bitmap {
	k := strings.ToLower(strings.TrimSpace(name))
	if k == "" {
		return nil
	}
	k = strings.TrimSuffix(k, ".webp")
	if !strings.HasPrefix(k, "ui-") {
		k = "ui-" + k
	}
	if bmp := Bitmap(k); bmp != nil {
		return bmp
	}
	return Bitmap(k + ".webp")
}
