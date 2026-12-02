package agentcli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
)

func TestSecretsExecInjectsEnvAndRedactsOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh -c")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Capability string         `json:"capability"`
			Input      map[string]any `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Capability != "secrets.exec_lease" || body.Input["alias"] != "wechat_mp" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":      true,
			"alias":   "wechat_mp",
			"bot_name": "自媒体发布",
			"env": map[string]string{
				"WECHAT_APP_ID":     "wx_public_123",
				"WECHAT_APP_SECRET": "top_secret_wx_99999",
			},
			"redact_values": []string{"top_secret_wx_99999"},
		})
	}))
	defer server.Close()

	lookup := mapLookup(map[string]string{
		"ASTRORDER_AGENT_TOKEN":          "token",
		"ASTRORDER_AGENT_URL":            server.URL,
		"ASTRORDER_CALLER_AGENT_ID":      "hermes",
		"ASTRORDER_CALLER_CONNECTION_ID": "local",
		"ASTRORDER_CALLER_PROFILE_NAME":  "default",
		"ASTRORDER_CALLER_RUNTIME":       "hermes",
		"ASTRORDER_CALLER_SESSION_ID":    "session-1",
	})

	var stdout, stderr bytes.Buffer
	code := Run(
		context.Background(),
		[]string{"secrets", "exec", "--alias", "wechat_mp", "--", "sh", "-c", `printf "id=%s sec=%s\n" "$WECHAT_APP_ID" "$WECHAT_APP_SECRET"; printf "err=%s\n" "$WECHAT_APP_SECRET" >&2`},
		strings.NewReader(""),
		&stdout,
		&stderr,
		lookup,
	)
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "id=wx_public_123") {
		t.Fatalf("expected public env var injected, stdout=%q", stdout.String())
	}
	if strings.Contains(stdout.String(), "top_secret_wx_99999") || strings.Contains(stderr.String(), "top_secret_wx_99999") {
		t.Fatalf("sensitive value leaked! stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "[REDACTED:SECRET]") || !strings.Contains(stderr.String(), "[REDACTED:SECRET]") {
		t.Fatalf("expected redaction marker, stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
}
