package bridge

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
)

// EnvWebView2AdditionalArgs is the Microsoft WebView2 environment variable read
// by both WebView2Loader.dll and MyGo's built-in Evergreen runtime loader when
// creating the shared WebView2 environment.
const EnvWebView2AdditionalArgs = "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS"

// WebViewLocale holds the resolved OS language pass-through payload applied to
// MyGo's native locale, WebView2 environment arguments, WebKitGTK/WKWebView,
// and the document-start navigator.language / navigator.languages guard script.
type WebViewLocale struct {
	Primary            string   // Primary Chromium/web BCP-47 tag (e.g. "zh-CN", "ja-JP", "en-US")
	Languages          []string // Ordered web fallback chain (e.g. ["zh-CN", "zh", "en"])
	AcceptLanguage     string   // RFC 9110 Accept-Language header value (e.g. "zh-CN,zh;q=0.9,en;q=0.8")
	ChromiumAcceptLang string   // Chromium --accept-lang comma list (e.g. "zh-CN,zh,en")
	PreloadScript      string   // Safe document-start JS aligning navigator.language(s) if mismatched
}

var defaultAppLocaleFallbacks = []string{"zh-Hans", "zh-Hant", "ja", "en"}

// NormalizeLocaleTag converts OS/POSIX/BCP-47 locale strings (such as
// "zh_CN.UTF-8", "zh_TW@euro", "zh-Hans-CN", or "en_US.utf8") into canonical
// BCP-47 tags accepted by mygo/i18n, returning "" for empty, C/POSIX, or
// invalid tags.
func NormalizeLocaleTag(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if i := strings.IndexByte(s, '@'); i >= 0 {
		// Preserve script modifiers (e.g. @latin) via i18n.Normalize, while
		// stripping currency/non-script modifiers like @euro if i18n rejects them.
		if norm := i18n.Normalize(s); norm != "" {
			return norm
		}
		s = s[:i]
	}
	if i := strings.IndexByte(s, '.'); i >= 0 {
		s = s[:i]
	}
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "", "C", "POSIX":
		return ""
	}
	return i18n.Normalize(s)
}

// ChromiumLocaleTag maps a locale string to the BCP-47 tag expected by
// Chromium/WebView2 (`--lang`, `--accept-lang`, `ICoreWebView2EnvironmentOptions`)
// and standard web servers. Chinese script tags are mapped to Chromium's region
// tags (`zh-CN`, `zh-TW`, `zh-HK`, `zh-MO`), matching MyGo's own windows backend.
func ChromiumLocaleTag(raw string) string {
	norm := NormalizeLocaleTag(raw)
	if norm == "" {
		return ""
	}
	parts := strings.Split(norm, "-")
	if !strings.EqualFold(parts[0], "zh") {
		return norm
	}
	for _, p := range parts[1:] {
		switch strings.ToUpper(p) {
		case "HK":
			return "zh-HK"
		case "MO":
			return "zh-MO"
		case "TW":
			return "zh-TW"
		case "CN":
			return "zh-CN"
		}
	}
	for _, p := range parts[1:] {
		if strings.EqualFold(p, "Hant") {
			return "zh-TW"
		}
	}
	return "zh-CN"
}

// BuildWebViewLanguages normalizes OS preferred language tags into an ordered,
// deduplicated web BCP-47 preference chain suitable for Chromium `--accept-lang`,
// HTTP `Accept-Language`, and JS `navigator.languages`.
//
// Example: ["zh_CN.UTF-8"] -> ["zh-CN", "zh", "en"].
// Returns nil when rawTags contains no valid OS language tags (never hardcoding
// a language when the host locale is unset or C/POSIX).
func BuildWebViewLanguages(rawTags []string) []string {
	var out []string
	seen := make(map[string]struct{}, len(rawTags)*2+1)
	add := func(tag string) {
		tag = strings.TrimSpace(tag)
		if tag == "" {
			return
		}
		key := strings.ToLower(tag)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		out = append(out, tag)
	}

	hasEnglish := false
	for _, raw := range rawTags {
		tag := ChromiumLocaleTag(raw)
		if tag == "" {
			continue
		}
		add(tag)
		base := baseLanguageSubtag(tag)
		if base != "" {
			add(base)
			if strings.EqualFold(base, "en") {
				hasEnglish = true
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	if !hasEnglish {
		add("en")
	}
	return out
}

func baseLanguageSubtag(tag string) string {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return ""
	}
	if idx := strings.IndexByte(tag, '-'); idx > 0 {
		return strings.ToLower(tag[:idx])
	}
	return strings.ToLower(tag)
}

// BuildAcceptLanguageHeader formats an ordered language list as an RFC 9110
// Accept-Language header value with descending quality weights (e.g.
// "zh-CN,zh;q=0.9,en;q=0.8").
func BuildAcceptLanguageHeader(langs []string) string {
	if len(langs) == 0 {
		return ""
	}
	var parts []string
	seen := make(map[string]struct{}, len(langs))
	for _, lang := range langs {
		lang = strings.TrimSpace(lang)
		if lang == "" {
			continue
		}
		key := strings.ToLower(lang)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		idx := len(parts)
		if idx == 0 {
			parts = append(parts, lang)
			continue
		}
		q := 10 - idx
		if q < 1 {
			break
		}
		parts = append(parts, fmt.Sprintf("%s;q=0.%d", lang, q))
	}
	return strings.Join(parts, ",")
}

// BuildChromiumAcceptLangFlag formats an ordered language list as a plain
// comma-separated BCP-47 list for Chromium's `--accept-lang=<list>` switch
// (without `;q=` weights, which Chromium computes automatically).
func BuildChromiumAcceptLangFlag(langs []string) string {
	if len(langs) == 0 {
		return ""
	}
	var out []string
	seen := make(map[string]struct{}, len(langs))
	for _, lang := range langs {
		lang = strings.TrimSpace(lang)
		if lang == "" {
			continue
		}
		key := strings.ToLower(lang)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, lang)
		if len(out) >= 10 {
			break
		}
	}
	return strings.Join(out, ",")
}

// MergeWebView2BrowserArgs idempotently appends `--lang=<primary>` and
// `--accept-lang=<list>` to existing WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS
// without clobbering existing user flags or duplicating either switch.
func MergeWebView2BrowserArgs(existing string, langs []string) string {
	trimmed := strings.TrimSpace(existing)
	if len(langs) == 0 {
		return trimmed
	}
	primary := strings.TrimSpace(langs[0])
	acceptLang := BuildChromiumAcceptLangFlag(langs)
	if primary == "" {
		return trimmed
	}

	tokens := splitBrowserArgs(trimmed)
	hasLang := false
	hasAcceptLang := false
	for _, tok := range tokens {
		unquoted := unquoteArgToken(tok)
		lower := strings.ToLower(unquoted)
		if lower == "--lang" || strings.HasPrefix(lower, "--lang=") {
			hasLang = true
		}
		if lower == "--accept-lang" || strings.HasPrefix(lower, "--accept-lang=") {
			hasAcceptLang = true
		}
	}

	var extra []string
	if !hasLang {
		extra = append(extra, "--lang="+primary)
	}
	if !hasAcceptLang && acceptLang != "" {
		extra = append(extra, "--accept-lang="+acceptLang)
	}
	if len(extra) == 0 {
		return trimmed
	}
	if trimmed == "" {
		return strings.Join(extra, " ")
	}
	return trimmed + " " + strings.Join(extra, " ")
}

func splitBrowserArgs(s string) []string {
	var tokens []string
	var cur strings.Builder
	var quote byte
	flush := func() {
		if cur.Len() > 0 {
			tokens = append(tokens, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			cur.WriteByte(ch)
			if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			quote = ch
			cur.WriteByte(ch)
		case ' ', '\t', '\r', '\n':
			flush()
		default:
			cur.WriteByte(ch)
		}
	}
	flush()
	return tokens
}

func unquoteArgToken(tok string) string {
	if len(tok) >= 2 && ((tok[0] == '"' && tok[len(tok)-1] == '"') || (tok[0] == '\'' && tok[len(tok)-1] == '\'')) {
		return tok[1 : len(tok)-1]
	}
	return tok
}

// BuildLocalePreloadScript returns a minimal, exception-safe document-start JS
// snippet injected via mygo.PageOptions.PreloadScript (with PreloadAllFrames)
// so SPAs reading `navigator.language` / `navigator.languages` see the OS
// system language even if an embedded WebView runtime falls back to en-US.
// When the engine already exposes the matching primary language, the script is
// a clean no-op.
func BuildLocalePreloadScript(langs []string) string {
	if len(langs) == 0 {
		return ""
	}
	primary := strings.TrimSpace(langs[0])
	if primary == "" {
		return ""
	}
	langsJSON, err := json.Marshal(langs)
	if err != nil {
		return ""
	}
	return fmt.Sprintf(`(() => {
  try {
    const preferred = %s;
    const primary = preferred[0];
    if (!primary || typeof navigator === "undefined") return;
    const want = primary.toLowerCase();
    const cur = String(navigator.language || "").toLowerCase();
    const curFirst = Array.isArray(navigator.languages) && navigator.languages.length > 0 ? String(navigator.languages[0] || "").toLowerCase() : "";
    if (cur === want && (curFirst === "" || curFirst === want)) return;
    const frozen = Object.freeze(preferred.slice());
    const proto = Object.getPrototypeOf(navigator) || (typeof Navigator !== "undefined" ? Navigator.prototype : null);
    const define = (obj, prop, getter) => {
      if (!obj) return false;
      try {
        Object.defineProperty(obj, prop, { get: getter, configurable: true, enumerable: true });
        return true;
      } catch (_) {
        return false;
      }
    };
    if (!define(proto, "language", () => primary)) {
      define(navigator, "language", () => primary);
    }
    if (!define(proto, "languages", () => frozen)) {
      define(navigator, "languages", () => frozen);
    }
  } catch (_) {}
})();`, string(langsJSON))
}

// BuildAppLanguages returns the BCP-47 language list registered with
// mygo.App.SetLanguages so MyGo's resolveLocale matches the user's real OS
// language instead of falling back to its default ["en"] (which would otherwise
// force ICoreWebView2EnvironmentOptions.Language="en" on Windows and put "en"
// first in WebKitGTK preferred languages on Linux).
//
// Every returned tag is guaranteed valid under i18n.Normalize so SetLanguages
// can never panic.
func BuildAppLanguages(osTags []string) []string {
	var out []string
	seen := make(map[string]struct{}, len(osTags)+len(defaultAppLocaleFallbacks))
	add := func(raw string) {
		tag := ChromiumLocaleTag(raw)
		if tag == "" {
			tag = NormalizeLocaleTag(raw)
		}
		if tag == "" || i18n.Normalize(tag) == "" {
			return
		}
		key := strings.ToLower(tag)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		out = append(out, tag)
	}
	for _, raw := range osTags {
		add(raw)
	}
	for _, fb := range defaultAppLocaleFallbacks {
		if norm := i18n.Normalize(fb); norm != "" {
			key := strings.ToLower(norm)
			if _, ok := seen[key]; !ok {
				seen[key] = struct{}{}
				out = append(out, norm)
			}
		}
	}
	return out
}

// ResolveWebViewLocale computes the complete WebViewLocale payload from raw OS
// language tags.
func ResolveWebViewLocale(rawTags []string) WebViewLocale {
	langs := BuildWebViewLanguages(rawTags)
	if len(langs) == 0 {
		return WebViewLocale{}
	}
	return WebViewLocale{
		Primary:            langs[0],
		Languages:          langs,
		AcceptLanguage:     BuildAcceptLanguageHeader(langs),
		ChromiumAcceptLang: BuildChromiumAcceptLangFlag(langs),
		PreloadScript:      BuildLocalePreloadScript(langs),
	}
}

// DetectSystemLanguages returns the user's preferred OS language tags without
// spawning any subprocess. MYGO_LOCALE (if valid) takes precedence to match
// MyGo's own override semantics.
func DetectSystemLanguages() []string {
	var out []string
	if override := strings.TrimSpace(os.Getenv("MYGO_LOCALE")); override != "" {
		out = append(out, override)
	}
	out = append(out, detectOSLanguages()...)
	return out
}

// ConfigureWebViewLocale initializes MyGo's supported languages and Windows
// WebView2 browser locale arguments from the OS system language. Call this in
// main() BEFORE mygo.App.Run() so MyGo's startLocale() and first WebView2
// environment creation inherit the user's real OS language instead of "en".
func ConfigureWebViewLocale() WebViewLocale {
	detected := DetectSystemLanguages()
	applyAppLanguages(BuildAppLanguages(detected))
	loc := ResolveWebViewLocale(detected)
	applyWindowsWebView2LocaleEnv(loc)
	return loc
}

// SyncWebViewLocaleFromApp merges MyGo's runtime App.PreferredLanguages() (when
// ready, e.g. macOS AppleLanguages when launched from Finder without LANG) with
// OS detection, updates App.SetLanguages if needed, and ensures Windows
// WebView2 environment args are configured before the first WebView spawns.
func SyncWebViewLocaleFromApp() WebViewLocale {
	var raw []string
	if override := strings.TrimSpace(os.Getenv("MYGO_LOCALE")); override != "" {
		raw = append(raw, override)
	}
	if mygo.App.IsReady() {
		raw = append(raw, mygo.App.PreferredLanguages()...)
	}
	raw = append(raw, detectOSLanguages()...)

	applyAppLanguages(BuildAppLanguages(raw))
	loc := ResolveWebViewLocale(raw)
	applyWindowsWebView2LocaleEnv(loc)
	return loc
}

func applyAppLanguages(tags []string) {
	if len(tags) == 0 {
		return
	}
	if slices.Equal(mygo.App.Languages(), tags) {
		return
	}
	mygo.App.SetLanguages(tags...)
}

func applyWindowsWebView2LocaleEnv(loc WebViewLocale) {
	if runtime.GOOS != "windows" {
		return
	}
	applyWebView2LocaleEnv(os.Getenv, os.Setenv, loc)
}

func applyWebView2LocaleEnv(getenv func(string) string, setenv func(string, string) error, loc WebViewLocale) {
	if getenv == nil || setenv == nil || len(loc.Languages) == 0 {
		return
	}
	existing := getenv(EnvWebView2AdditionalArgs)
	merged := MergeWebView2BrowserArgs(existing, loc.Languages)
	if merged != "" && merged != existing {
		_ = setenv(EnvWebView2AdditionalArgs, merged)
	}
}

// parseEnvLocaleList reads standard Unix/gettext locale environment variables
// in glibc/MyGo priority order (MYGO_LOCALE, LANGUAGE, LC_ALL, LC_MESSAGES, LANG).
func parseEnvLocaleList(getenv func(string) string) []string {
	if getenv == nil {
		return nil
	}
	var out []string
	if v := strings.TrimSpace(getenv("MYGO_LOCALE")); v != "" {
		out = append(out, v)
	}

	msgLocale := ""
	explicitPOSIXC := false
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			upper := strings.ToUpper(v)
			if upper == "C" || upper == "POSIX" || strings.HasPrefix(upper, "C.") {
				explicitPOSIXC = true
				msgLocale = ""
				break
			}
			msgLocale = v
			break
		}
	}
	if !explicitPOSIXC {
		if langList := strings.TrimSpace(getenv("LANGUAGE")); langList != "" {
			for _, part := range strings.Split(langList, ":") {
				if p := strings.TrimSpace(part); p != "" {
					out = append(out, p)
				}
			}
		}
	}
	if msgLocale != "" {
		out = append(out, msgLocale)
	}
	return out
}
