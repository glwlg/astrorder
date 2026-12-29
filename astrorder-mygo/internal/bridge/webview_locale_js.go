//go:build js && wasm

package bridge

import "syscall/js"

// detectOSLanguages reads the browser host's navigator.languages / navigator.language
// in GOOS=js WASM builds without throwing in headless runtimes.
func detectOSLanguages() []string {
	nav := js.Global().Get("navigator")
	if nav.IsUndefined() || nav.IsNull() {
		return nil
	}
	var out []string
	langs := nav.Get("languages")
	if !langs.IsUndefined() && !langs.IsNull() && langs.Length() > 0 {
		for i := 0; i < langs.Length(); i++ {
			v := langs.Index(i)
			if v.Type() == js.TypeString {
				if s := v.String(); s != "" {
					out = append(out, s)
				}
			}
		}
	}
	if len(out) == 0 {
		if lang := nav.Get("language"); lang.Type() == js.TypeString {
			if s := lang.String(); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}
