package bridge

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
)

func TestNormalizeAndChromiumLocaleTag(t *testing.T) {
	normCases := []struct {
		raw  string
		want string
	}{
		{"zh_CN.UTF-8", "zh-CN"},
		{"zh_TW.utf8", "zh-TW"},
		{"zh_CN@euro", "zh-CN"},
		{"zh-Hans-CN", "zh-Hans-CN"},
		{"zh-Hant-HK", "zh-Hant-HK"},
		{"en_US.UTF-8", "en-US"},
		{"ja_JP.UTF-8", "ja-JP"},
		{"ko_KR.UTF-8", "ko-KR"},
		{"de_DE.UTF-8", "de-DE"},
		{"C", ""},
		{"POSIX", ""},
		{"C.UTF-8", ""},
		{"", ""},
		{"   ", ""},
		{"12345", ""},
		{"###", ""},
		{"not a valid locale!", ""},
	}
	for _, tc := range normCases {
		if got := NormalizeLocaleTag(tc.raw); got != tc.want {
			t.Errorf("NormalizeLocaleTag(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	chromiumCases := []struct {
		raw  string
		want string
	}{
		{"zh_CN.UTF-8", "zh-CN"},
		{"zh-Hans-CN", "zh-CN"},
		{"zh-Hans", "zh-CN"},
		{"zh-Hans-SG", "zh-CN"},
		{"zh", "zh-CN"},
		{"zh-Hant", "zh-TW"},
		{"zh-Hant-TW", "zh-TW"},
		{"zh_TW.UTF-8", "zh-TW"},
		{"zh-Hant-HK", "zh-HK"},
		{"zh-HK", "zh-HK"},
		{"zh-MO", "zh-MO"},
		{"en_US.UTF-8", "en-US"},
		{"en-GB", "en-GB"},
		{"ja_JP.UTF-8", "ja-JP"},
		{"de-DE", "de-DE"},
		{"C.UTF-8", ""},
	}
	for _, tc := range chromiumCases {
		if got := ChromiumLocaleTag(tc.raw); got != tc.want {
			t.Errorf("ChromiumLocaleTag(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestBuildWebViewLanguagesAndHeaders(t *testing.T) {
	cases := []struct {
		name           string
		raw            []string
		wantLangs      []string
		wantAcceptHdr  string
		wantChromeFlag string
	}{
		{
			name:           "simplified chinese unix locale",
			raw:            []string{"zh_CN.UTF-8"},
			wantLangs:      []string{"zh-CN", "zh", "en"},
			wantAcceptHdr:  "zh-CN,zh;q=0.9,en;q=0.8",
			wantChromeFlag: "zh-CN,zh,en",
		},
		{
			name:           "chinese plus secondary english",
			raw:            []string{"zh-Hans-CN", "en-US"},
			wantLangs:      []string{"zh-CN", "zh", "en-US", "en"},
			wantAcceptHdr:  "zh-CN,zh;q=0.9,en-US;q=0.8,en;q=0.7",
			wantChromeFlag: "zh-CN,zh,en-US,en",
		},
		{
			name:           "traditional chinese taiwan",
			raw:            []string{"zh-Hant-TW"},
			wantLangs:      []string{"zh-TW", "zh", "en"},
			wantAcceptHdr:  "zh-TW,zh;q=0.9,en;q=0.8",
			wantChromeFlag: "zh-TW,zh,en",
		},
		{
			name:           "japanese and british english",
			raw:            []string{"ja_JP.UTF-8", "en_GB.UTF-8"},
			wantLangs:      []string{"ja-JP", "ja", "en-GB", "en"},
			wantAcceptHdr:  "ja-JP,ja;q=0.9,en-GB;q=0.8,en;q=0.7",
			wantChromeFlag: "ja-JP,ja,en-GB,en",
		},
		{
			name:           "english only does not duplicate en",
			raw:            []string{"en-US"},
			wantLangs:      []string{"en-US", "en"},
			wantAcceptHdr:  "en-US,en;q=0.9",
			wantChromeFlag: "en-US,en",
		},
		{
			name:           "german dynamically preserved",
			raw:            []string{"de-DE"},
			wantLangs:      []string{"de-DE", "de", "en"},
			wantAcceptHdr:  "de-DE,de;q=0.9,en;q=0.8",
			wantChromeFlag: "de-DE,de,en",
		},
		{
			name:           "empty and posix locales never hardcode a language",
			raw:            []string{"", "C", "POSIX", "C.UTF-8"},
			wantLangs:      nil,
			wantAcceptHdr:  "",
			wantChromeFlag: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			loc := ResolveWebViewLocale(tc.raw)
			if !slices.Equal(loc.Languages, tc.wantLangs) {
				t.Fatalf("Languages = %v, want %v", loc.Languages, tc.wantLangs)
			}
			if loc.AcceptLanguage != tc.wantAcceptHdr {
				t.Fatalf("AcceptLanguage = %q, want %q", loc.AcceptLanguage, tc.wantAcceptHdr)
			}
			if loc.ChromiumAcceptLang != tc.wantChromeFlag {
				t.Fatalf("ChromiumAcceptLang = %q, want %q", loc.ChromiumAcceptLang, tc.wantChromeFlag)
			}
			if len(tc.wantLangs) > 0 {
				if loc.Primary != tc.wantLangs[0] {
					t.Fatalf("Primary = %q, want %q", loc.Primary, tc.wantLangs[0])
				}
				if loc.PreloadScript == "" {
					t.Fatalf("expected non-empty PreloadScript for %v", tc.wantLangs)
				}
				if !strings.Contains(loc.PreloadScript, `"`+tc.wantLangs[0]+`"`) {
					t.Fatalf("PreloadScript missing primary tag %q: %s", tc.wantLangs[0], loc.PreloadScript)
				}
			} else if loc.Primary != "" || loc.PreloadScript != "" {
				t.Fatalf("expected empty WebViewLocale for invalid inputs, got %+v", loc)
			}
		})
	}
}

func TestMergeWebView2BrowserArgsIdempotentAndNonDestructive(t *testing.T) {
	zhLangs := BuildWebViewLanguages([]string{"zh_CN.UTF-8", "en_US.UTF-8"})

	cases := []struct {
		name     string
		existing string
		langs    []string
		want     string
	}{
		{
			name:     "empty existing",
			existing: "",
			langs:    zhLangs,
			want:     "--lang=zh-CN --accept-lang=zh-CN,zh,en-US,en",
		},
		{
			name:     "preserves existing flags and quoted values",
			existing: `--proxy-server="http://127.0.0.1:7890" --remote-debugging-port=9222`,
			langs:    zhLangs,
			want:     `--proxy-server="http://127.0.0.1:7890" --remote-debugging-port=9222 --lang=zh-CN --accept-lang=zh-CN,zh,en-US,en`,
		},
		{
			name:     "does not override user --lang=",
			existing: "--lang=ja-JP --disable-gpu",
			langs:    zhLangs,
			want:     "--lang=ja-JP --disable-gpu --accept-lang=zh-CN,zh,en-US,en",
		},
		{
			name:     "does not override space-separated --lang",
			existing: "--lang ja-JP",
			langs:    zhLangs,
			want:     "--lang ja-JP --accept-lang=zh-CN,zh,en-US,en",
		},
		{
			name:     "does not override user --accept-lang=",
			existing: "--accept-lang=fr-FR,fr",
			langs:    zhLangs,
			want:     "--accept-lang=fr-FR,fr --lang=zh-CN",
		},
		{
			name:     "does not false-match suffix flags like --foo-lang=",
			existing: "--foo-lang=bar --custom-accept-lang=baz",
			langs:    zhLangs,
			want:     "--foo-lang=bar --custom-accept-lang=baz --lang=zh-CN --accept-lang=zh-CN,zh,en-US,en",
		},
		{
			name:     "empty langs keeps existing unchanged",
			existing: "--remote-debugging-port=0",
			langs:    nil,
			want:     "--remote-debugging-port=0",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := MergeWebView2BrowserArgs(tc.existing, tc.langs)
			if got != tc.want {
				t.Fatalf("MergeWebView2BrowserArgs(%q) = %q, want %q", tc.existing, got, tc.want)
			}
			// Idempotency: merging a second time must be a strict no-op.
			again := MergeWebView2BrowserArgs(got, tc.langs)
			if again != got {
				t.Fatalf("MergeWebView2BrowserArgs not idempotent: first=%q second=%q", got, again)
			}
		})
	}
}

func TestBuildAppLanguagesMatchesOSAndNeverPanics(t *testing.T) {
	for _, tc := range []struct {
		name      string
		osTags    []string
		wantFirst string
	}{
		{"chinese simplified", []string{"zh-Hans-CN", "en-US"}, "zh-CN"},
		{"chinese traditional", []string{"zh-Hant-TW"}, "zh-TW"},
		{"korean dynamically included", []string{"ko-KR", "en-US"}, "ko-KR"},
		{"german dynamically included", []string{"de_DE.UTF-8"}, "de-DE"},
		{"english", []string{"en-US"}, "en-US"},
		{"garbage and posix fallback", []string{"", "C", "POSIX", "###"}, "zh-Hans"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			appLangs := BuildAppLanguages(tc.osTags)
			if len(appLangs) == 0 {
				t.Fatalf("expected non-empty BuildAppLanguages")
			}
			if appLangs[0] != tc.wantFirst {
				t.Fatalf("BuildAppLanguages(%v)[0] = %q, want %q (all=%v)", tc.osTags, appLangs[0], tc.wantFirst, appLangs)
			}
			for _, tag := range appLangs {
				if i18n.Normalize(tag) == "" {
					t.Fatalf("BuildAppLanguages returned tag %q rejected by mygo/i18n.Normalize (would panic SetLanguages)", tag)
				}
			}
			// Confirm mygo's i18n.Match resolves the user's real OS language (NOT "en").
			if len(tc.osTags) > 0 && NormalizeLocaleTag(tc.osTags[0]) != "" {
				matched := i18n.Match([]string{NormalizeLocaleTag(tc.osTags[0])}, appLangs)
				if matched != tc.wantFirst {
					t.Fatalf("i18n.Match(%q, %v) = %q, want %q", tc.osTags[0], appLangs, matched, tc.wantFirst)
				}
			}
		})
	}
}

func TestParseEnvLocaleList(t *testing.T) {
	envOf := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}

	got := parseEnvLocaleList(envOf(map[string]string{
		"LANGUAGE": "zh_CN:ja_JP",
		"LANG":     "zh_CN.UTF-8",
	}))
	want := []string{"zh_CN", "ja_JP", "zh_CN.UTF-8"}
	if !slices.Equal(got, want) {
		t.Fatalf("parseEnvLocaleList = %v, want %v", got, want)
	}

	// MYGO_LOCALE wins first.
	gotOverride := parseEnvLocaleList(envOf(map[string]string{
		"MYGO_LOCALE": "ja-JP",
		"LANG":        "en_US.UTF-8",
	}))
	if len(gotOverride) < 2 || gotOverride[0] != "ja-JP" {
		t.Fatalf("expected MYGO_LOCALE first, got %v", gotOverride)
	}

	// Explicit LC_ALL=C suppresses LANGUAGE just like glibc/gettext.
	gotC := parseEnvLocaleList(envOf(map[string]string{
		"LC_ALL":   "C",
		"LANGUAGE": "zh_CN",
		"LANG":     "zh_CN.UTF-8",
	}))
	if len(gotC) != 0 {
		t.Fatalf("expected explicit LC_ALL=C to suppress locale, got %v", gotC)
	}

	// LANGUAGE still works when LC_ALL/LC_MESSAGES/LANG are unset.
	gotLangOnly := parseEnvLocaleList(envOf(map[string]string{
		"LANGUAGE": "zh_TW:en_US",
	}))
	if !slices.Equal(gotLangOnly, []string{"zh_TW", "en_US"}) {
		t.Fatalf("expected LANGUAGE fallback when LANG unset, got %v", gotLangOnly)
	}
}

func TestConfigureWebViewLocaleSmokeAndEnvSetter(t *testing.T) {
	t.Cleanup(func() {
		mygo.App.SetLanguages()
	})
	t.Setenv("MYGO_LOCALE", "zh_CN.UTF-8")
	loc := ConfigureWebViewLocale()
	if loc.Primary != "zh-CN" {
		t.Fatalf("ConfigureWebViewLocale().Primary = %q, want zh-CN", loc.Primary)
	}
	if loc.AcceptLanguage != "zh-CN,zh;q=0.9,en;q=0.8" {
		t.Fatalf("ConfigureWebViewLocale().AcceptLanguage = %q, want zh-CN,zh;q=0.9,en;q=0.8", loc.AcceptLanguage)
	}
	if loc.PreloadScript == "" {
		t.Fatalf("expected non-empty PreloadScript")
	}
	if langs := mygo.App.Languages(); len(langs) == 0 || langs[0] != "zh-CN" {
		t.Fatalf("expected mygo.App.Languages() to start with zh-CN, got %v", langs)
	}

	// Verify Windows WebView2 env var wiring preserves existing flags and stays idempotent.
	env := map[string]string{
		EnvWebView2AdditionalArgs: "--remote-debugging-port=0",
	}
	sets := 0
	getenv := func(k string) string { return env[k] }
	setenv := func(k, v string) error {
		sets++
		env[k] = v
		return nil
	}
	applyWebView2LocaleEnv(getenv, setenv, loc)
	wantEnv := "--remote-debugging-port=0 --lang=zh-CN --accept-lang=zh-CN,zh,en"
	if env[EnvWebView2AdditionalArgs] != wantEnv {
		t.Fatalf("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS = %q, want %q", env[EnvWebView2AdditionalArgs], wantEnv)
	}
	applyWebView2LocaleEnv(getenv, setenv, loc)
	if sets != 1 {
		t.Fatalf("expected second applyWebView2LocaleEnv to be a no-op, got %d setenv calls", sets)
	}
}
