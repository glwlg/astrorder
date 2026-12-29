package agentcli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRunCatalogMakesOneRequest(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		if request.Method != http.MethodPost || request.URL.Path != "/api/v1/agent/invoke" {
			t.Errorf("request = %s %s", request.Method, request.URL.Path)
		}
		if got := request.Header.Get("Authorization"); got != "Bearer agent-token" {
			t.Errorf("authorization = %q", got)
		}
		if got := request.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("content type = %q", got)
		}
		decoder := json.NewDecoder(request.Body)
		decoder.UseNumber()
		var body map[string]any
		if err := decoder.Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if body["capability"] != "catalog.list" {
			t.Errorf("capability = %#v", body["capability"])
		}
		input, ok := body["input"].(map[string]any)
		if !ok || len(input) != 0 {
			t.Errorf("input = %#v", body["input"])
		}
		response.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(response, `{"message":"你好"}`)
	}))
	defer server.Close()

	environment := map[string]string{
		"ASTRORDER_AGENT_TOKEN": "agent-token",
		"ASTRORDER_AGENT_URL":   server.URL,
	}
	lookup := func(key string) (string, bool) {
		value, ok := environment[key]
		return value, ok
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	code := Run(context.Background(), []string{"catalog"}, strings.NewReader(""), &stdout, &stderr, lookup)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %q", code, stderr.String())
	}
	if got, want := stdout.String(), "{\n  \"message\": \"你好\"\n}\n"; got != want {
		t.Fatalf("stdout = %q, want %q", got, want)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q", stderr.String())
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests = %d, want 1", got)
	}
}

func TestResolveCallerSupportsAntigravityConversationID(t *testing.T) {
	env := map[string]string{
		"ASTRORDER_CALLER_AGENT_ID":      "agy-wsl",
		"ASTRORDER_CALLER_CONNECTION_ID": "wsl-main",
		"ASTRORDER_CALLER_PROFILE_NAME":  "default",
		"ANTIGRAVITY_CONVERSATION_ID":    "52794208-5f2e-4120-a6b1-99e5ee29c7f1",
	}
	caller, err := resolveCaller(func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}, Config{})
	if err != nil {
		t.Fatalf("resolveCaller antigravity: %v", err)
	}
	if caller.Runtime != "antigravity" || caller.SessionID != "52794208-5f2e-4120-a6b1-99e5ee29c7f1" || caller.ConnectionID != "wsl-main" {
		t.Fatalf("unexpected caller: %+v", caller)
	}
}

func TestRunMindPreFlightResolveWithFieldFlags(t *testing.T) {
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		decoder := json.NewDecoder(r.Body)
		if err := decoder.Decode(&gotBody); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer server.Close()

	env := map[string]string{
		"ASTRORDER_AGENT_TOKEN": "agent-token",
		"ASTRORDER_AGENT_URL":   server.URL,
	}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	var stdout, stderr bytes.Buffer
	code := Run(
		context.Background(),
		[]string{
			"mind", "preflight", "resolve",
			"--id", "pfp_123",
			"--option-id", "approve",
			"--user-input", "同意",
			"--field", "影响范围=三级",
			"--field", "变更类型=常规变更",
		},
		strings.NewReader(""),
		&stdout,
		&stderr,
		lookup,
	)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %q", code, stderr.String())
	}
	if gotBody["capability"] != "mind.preflight.resolve" {
		t.Fatalf("capability = %#v", gotBody["capability"])
	}
	input, _ := gotBody["input"].(map[string]any)
	if input["id"] != "pfp_123" || input["option_id"] != "approve" || input["user_input"] != "同意" {
		t.Fatalf("unexpected input: %#v", input)
	}
	fv, _ := input["form_values"].(map[string]any)
	if fv["影响范围"] != "三级" || fv["变更类型"] != "常规变更" {
		t.Fatalf("unexpected form_values: %#v", fv)
	}
}
