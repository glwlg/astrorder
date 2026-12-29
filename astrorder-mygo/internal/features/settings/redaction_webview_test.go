package settings

import (
	"net/url"
	"testing"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/features/plugins_host"
	"astrorder.dev/mygo/internal/state"
)

func TestRedactionWebViewSpecAndHostWiring(t *testing.T) {
	spec := RedactionWebViewerSpec()
	if spec.TargetURL != "/settings?tab=redaction&embed=1" {
		t.Fatalf("unexpected redaction TargetURL: %q", spec.TargetURL)
	}
	if !spec.HideToolbar || !spec.HideCloseButtons {
		t.Fatalf("expected HideToolbar and HideCloseButtons for seamless settings pane, got %+v", spec)
	}

	st := state.NewStore()
	st.SetDark(true)
	client := api.NewClientWithHTTP("http://127.0.0.1:30001", "tok-redaction", nil)
	host := plugins_host.New(bridge.NewWebHost(), client, st)
	resolved := host.ResolveTargetURL(spec)
	u, err := url.Parse(resolved)
	if err != nil {
		t.Fatalf("parse resolved URL %q: %v", resolved, err)
	}
	q := u.Query()
	if u.Path != "/settings" || q.Get("tab") != "redaction" || q.Get("embed") != "1" || q.Get("theme") != "dark" || q.Get("token") != "tok-redaction" {
		t.Fatalf("unexpected resolved redaction WebView URL: %q", resolved)
	}

	pg := NewPage(st, client, nil, Callbacks{})
	mainHost := plugins_host.New(bridge.NewWebHost(), client, st)
	standaloneHost := plugins_host.New(bridge.NewWebHost(), client, st)
	pg.SetMainPluginHost(mainHost)
	pg.SetStandalonePluginHost(standaloneHost)

	// Main mode chooses mainHost; standalone mode chooses standaloneHost.
	pg.mu.Lock()
	pg.standaloneMode = false
	pg.mu.Unlock()
	if pg.activeRedactionHost() != mainHost {
		t.Fatalf("expected mainHost in main mode")
	}
	pg.mu.Lock()
	pg.standaloneMode = true
	pg.mu.Unlock()
	if pg.activeRedactionHost() != standaloneHost {
		t.Fatalf("expected standaloneHost in standalone mode")
	}

	// Safe release when idle or active.
	pg.mu.Lock()
	pg.redactionWebActive = true
	pg.redactionActiveHost = standaloneHost
	pg.mu.Unlock()
	pg.ReleaseRedactionWebView()
	pg.mu.Lock()
	activeAfterRelease := pg.redactionWebActive
	pg.mu.Unlock()
	if activeAfterRelease {
		t.Fatalf("expected redactionWebActive == false after ReleaseRedactionWebView")
	}
}
