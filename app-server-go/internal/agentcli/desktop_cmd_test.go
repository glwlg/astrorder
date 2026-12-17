package agentcli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDesktopSubcommandsAndImageMaterialization(t *testing.T) {
	pngBytes := []byte("\x89PNG\r\n\x1a\nfake-desktop")
	encoded := base64.StdEncoding.EncodeToString(pngBytes)
	var seen []observedRequest

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Capability string         `json:"capability"`
			Input      map[string]any `json:"input"`
		}
		_ = json.Unmarshal(raw, &body)
		seen = append(seen, observedRequest{capability: body.Capability, input: body.Input})
		if body.Capability == "ext.desktop-control.screenshot" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"platform": "windows",
				"backend":  "windows-mcp",
				"images":   []map[string]any{{"mime_type": "image/png", "data_base64": encoded}},
			})
			return
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer server.Close()
	env := mapLookup(baseEnv(server.URL))

	outFile := filepath.Join(t.TempDir(), "crop.png")
	cases := []struct {
		name           string
		args           []string
		wantCapability string
		checkInput     func(t *testing.T, input map[string]any)
	}{
		{
			name:           "screenshot with region and output file",
			args:           []string{"desktop", "screenshot", "--region", "10,20,600,400", "--annotation", "-o", outFile},
			wantCapability: "ext.desktop-control.screenshot",
			checkInput: func(t *testing.T, input map[string]any) {
				if input["region"] != "10,20,600,400" || input["use_annotation"] != true {
					t.Fatalf("input = %#v", input)
				}
			},
		},
		{
			name:           "snapshot with vision and dom",
			args:           []string{"desktop", "snapshot", "--vision", "--dom", "--region", "0,0,800,600"},
			wantCapability: "ext.desktop-control.snapshot",
			checkInput: func(t *testing.T, input map[string]any) {
				if input["use_vision"] != true || input["use_dom"] != true || input["region"] != "0,0,800,600" {
					t.Fatalf("input = %#v", input)
				}
			},
		},
		{
			name:           "click by label",
			args:           []string{"desktop", "click", "--label", "12", "--clicks", "2"},
			wantCapability: "ext.desktop-control.click",
			checkInput: func(t *testing.T, input map[string]any) {
				if input["label"] != float64(12) || input["clicks"] != float64(2) {
					t.Fatalf("input = %#v", input)
				}
			},
		},
		{
			name:           "type with clear and enter",
			args:           []string{"desktop", "type", "--label", "5", "--text", "hello", "--clear", "--enter"},
			wantCapability: "ext.desktop-control.type",
			checkInput: func(t *testing.T, input map[string]any) {
				if input["text"] != "hello" || input["clear"] != true || input["press_enter"] != true {
					t.Fatalf("input = %#v", input)
				}
			},
		},
		{
			name:           "multi-edit",
			args:           []string{"desktop", "multi-edit", "--labels", `[[1,"a"],[2,"b"]]`},
			wantCapability: "ext.desktop-control.multi_edit",
			checkInput: func(t *testing.T, input map[string]any) {
				if input["labels"] != `[[1,"a"],[2,"b"]]` {
					t.Fatalf("input = %#v", input)
				}
			},
		},
		{
			name:           "multi-select no-ctrl",
			args:           []string{"desktop", "multi-select", "--labels", "3,5,7", "--no-ctrl"},
			wantCapability: "ext.desktop-control.multi_select",
			checkInput: func(t *testing.T, input map[string]any) {
				if input["labels"] != "3,5,7" || input["press_ctrl"] != false {
					t.Fatalf("input = %#v", input)
				}
			},
		},
		{
			name:           "fractional wait",
			args:           []string{"desktop", "wait", "--duration", "0.5"},
			wantCapability: "ext.desktop-control.wait",
			checkInput: func(t *testing.T, input map[string]any) {
				if input["duration"] != "0.5" {
					t.Fatalf("input = %#v", input)
				}
			},
		},
		{
			name:           "shortcut",
			args:           []string{"desktop", "shortcut", "--keys", "ctrl+s"},
			wantCapability: "ext.desktop-control.shortcut",
			checkInput: func(t *testing.T, input map[string]any) {
				if input["shortcut"] != "ctrl+s" {
					t.Fatalf("input = %#v", input)
				}
			},
		},
		{
			name:           "avatar-display",
			args:           []string{"desktop", "avatar-display", "--mode", "hidden", "--reason", "video"},
			wantCapability: "ext.desktop-control.avatar_display",
			checkInput: func(t *testing.T, input map[string]any) {
				if input["mode"] != "hidden" || input["reason"] != "video" {
					t.Fatalf("input = %#v", input)
				}
			},
		},
		{
			name:           "windows list",
			args:           []string{"desktop", "windows", "--app", "Paint", "--on-screen"},
			wantCapability: "ext.desktop-control.windows",
			checkInput: func(t *testing.T, input map[string]any) {
				if input["app"] != "Paint" || input["on_screen_only"] != true {
					t.Fatalf("input = %#v", input)
				}
			},
		},
		{
			name:           "batch steps with window target and delivery",
			args:           []string{"desktop", "steps", "--pid", "4242", "--window-id", "9001", "--delivery", "background", "--foreground-fallback", "--steps", `[{"tool":"drag","args":{"from_x":1,"from_y":2,"to_x":3,"to_y":4}}]`, "--observe"},
			wantCapability: "ext.desktop-control.steps",
			checkInput: func(t *testing.T, input map[string]any) {
				if input["pid"] != float64(4242) || input["window_id"] != float64(9001) || input["delivery_mode"] != "background" || input["foreground_fallback"] != true {
					t.Fatalf("input = %#v", input)
				}
				if _, ok := input["observe"].(map[string]any); !ok {
					t.Fatalf("expected observe object, got %#v", input["observe"])
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := len(seen)
			var stdout, stderr bytes.Buffer
			code := Run(context.Background(), tc.args, strings.NewReader(""), &stdout, &stderr, env)
			if code != 0 || stderr.Len() != 0 {
				t.Fatalf("exit=%d stderr=%q", code, stderr.String())
			}
			if len(seen) != before+1 {
				t.Fatalf("expected 1 request, got %d", len(seen)-before)
			}
			req := seen[len(seen)-1]
			if req.capability != tc.wantCapability {
				t.Fatalf("capability=%q want %q", req.capability, tc.wantCapability)
			}
			tc.checkInput(t, req.input)
		})
	}

	saved, err := os.ReadFile(outFile)
	if err != nil || !bytes.Equal(saved, pngBytes) {
		t.Fatalf("screenshot not materialized to %s: got=%q err=%v", outFile, saved, err)
	}
}
