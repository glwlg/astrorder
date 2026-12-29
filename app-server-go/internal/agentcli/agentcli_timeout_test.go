package agentcli

import (
	"testing"
	"time"
)

func TestResolveRequestTimeoutForWebSentinelAndPayload(t *testing.T) {
	if got := resolveRequestTimeout("ext.web-sentinel.remote_scrape", nil, 0); got != 15*time.Minute {
		t.Fatalf("remote_scrape default timeout = %v, want 15m", got)
	}
	if got := resolveRequestTimeout("ext.web-sentinel.remote_scrape", map[string]any{"timeout_sec": 1200}, 0); got != 1230*time.Second {
		t.Fatalf("remote_scrape custom timeout_sec=1200 -> %v, want 1230s", got)
	}
	if got := resolveRequestTimeout("ext.web-sentinel.remote_scrape", map[string]any{"timeout_sec": 99999}, 0); got != maxPayloadRequestTimeout {
		t.Fatalf("remote_scrape huge timeout_sec should cap at %v, got %v", maxPayloadRequestTimeout, got)
	}
	if got := resolveRequestTimeout("ext.web-sentinel.sniff_tab", nil, 0); got != 2*time.Minute {
		t.Fatalf("web-sentinel other cap timeout = %v, want 2m", got)
	}
	if got := resolveRequestTimeout("ext.custom.slow", map[string]any{"timeout_sec": "300"}, 0); got != 330*time.Second {
		t.Fatalf("generic ext payload timeout_sec='300' -> %v, want 330s", got)
	}
	if got := resolveRequestTimeout("sessions.list", nil, 0); got != defaultRequestTimeout {
		t.Fatalf("default capability timeout = %v, want %v", got, defaultRequestTimeout)
	}
	if got := resolveRequestTimeout("ext.web-sentinel.remote_scrape", nil, 5*time.Second); got != 5*time.Second {
		t.Fatalf("explicit config timeout should win, got %v", got)
	}
}
