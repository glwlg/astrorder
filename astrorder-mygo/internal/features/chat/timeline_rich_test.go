package chat

import (
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func TestDedupeToolPayload(t *testing.T) {
	t.Run("collapses Antigravity case/alias duplicates and drops WaitMsBeforeAsync", func(t *testing.T) {
		payload := map[string]any{
			"Path":              "/workspace/demo/src/app.ts",
			"path":              "/workspace/demo/src/app.ts",
			"StartLine":         float64(10),
			"start_line":        10,
			"EndLine":           float64(40),
			"end_line":          40,
			"WaitMsBeforeAsync": float64(5000),
			"emptyField":        "",
			"nilField":          nil,
		}
		entries := dedupeToolPayload(payload)
		wantKeys := []string{"path", "start_line", "end_line"}
		wantLabels := []string{"路径", "起始行", "结束行"}
		gotKeys := make([]string, len(entries))
		gotLabels := make([]string, len(entries))
		for i, e := range entries {
			gotKeys[i] = e.Key
			gotLabels[i] = e.Label
		}
		if !reflect.DeepEqual(gotKeys, wantKeys) {
			t.Fatalf("dedupeToolPayload keys = %v, want %v", gotKeys, wantKeys)
		}
		if !reflect.DeepEqual(gotLabels, wantLabels) {
			t.Fatalf("dedupeToolPayload labels = %v, want %v", gotLabels, wantLabels)
		}
		if formatToolParamValue(entries[1].Value) != "10" {
			t.Fatalf("expected clean int formatting for StartLine float64(10), got %q", formatToolParamValue(entries[1].Value))
		}

		// Deterministic ordering across repeated map iterations.
		for iter := 0; iter < 20; iter++ {
			again := dedupeToolPayload(payload)
			for i := range entries {
				if again[i].Key != entries[i].Key || again[i].Label != entries[i].Label {
					t.Fatalf("non-deterministic dedupeToolPayload order on iter %d: %+v vs %+v", iter, again, entries)
				}
			}
		}
	})

	t.Run("maps Chinese friendly labels for invoke_subagent and shell params", func(t *testing.T) {
		entries := dedupeToolPayload(map[string]any{
			"Role":          "Codebase Researcher",
			"TypeName":      "research",
			"Prompt":        "Inspect auth flow",
			"CommandLine":   "go test ./...",
			"cmd":           "go test ./...",
			"Cwd":           "/workspace/demo",
			"BypassSandbox": true,
			"IsDaemon":      false,
			"Overwrite":     true,
		})
		byKey := make(map[string]toolParamEntry, len(entries))
		for _, e := range entries {
			byKey[e.Key] = e
		}
		checks := map[string]string{
			"Role":           "角色",
			"TypeName":       "类型",
			"Prompt":         "提示词",
			"command":        "命令",
			"cwd":            "工作目录",
			"bypass_sandbox": "跳过沙箱",
			"is_daemon":      "常驻进程",
			"overwrite":      "覆盖写入",
		}
		for k, wantLbl := range checks {
			e, ok := byKey[k]
			if !ok {
				t.Fatalf("missing canonical key %q in %+v", k, entries)
			}
			if e.Label != wantLbl {
				t.Fatalf("key %q label = %q, want %q", k, e.Label, wantLbl)
			}
		}
	})

	t.Run("extractToolPayloadMap falls back to filtered non-meta keys on m.Tool", func(t *testing.T) {
		// Case 1: arguments present -> uses arguments
		p1 := extractToolPayloadMap(map[string]any{
			"name":   "read_file",
			"status": "completed",
			"arguments": map[string]any{
				"Path": "/repo/main.go",
			},
		})
		if p1["Path"] != "/repo/main.go" || len(p1) != 1 {
			t.Fatalf("unexpected arguments payload: %+v", p1)
		}

		// Case 2: arguments empty/missing -> falls back to filtered non-meta keys
		p2 := extractToolPayloadMap(map[string]any{
			"name":      "read_file",
			"title":     "读取 main.go",
			"status":    "completed",
			"output":    "raw out",
			"Path":      "/repo/main.go",
			"StartLine": 1,
		})
		if p2["Path"] != "/repo/main.go" || p2["StartLine"] != 1 || p2["name"] != nil || p2["status"] != nil || p2["output"] != nil {
			t.Fatalf("unexpected fallback payload: %+v", p2)
		}

		// Case 3: meta-only tool map -> nil payload
		p3 := extractToolPayloadMap(map[string]any{
			"name":   "grep_search",
			"title":  "搜索",
			"status": "completed",
		})
		if len(p3) != 0 {
			t.Fatalf("expected empty payload for meta-only tool map, got %+v", p3)
		}
	})
}

func TestTimelineRichStepCardsAndInteractions(t *testing.T) {
	type jumpCall struct {
		path    string
		line    int
		endLine int
	}
	var jumpMu sync.Mutex
	var jumps []jumpCall
	setTimelineRichJumpHook(func(path string, line, endLine int) {
		jumpMu.Lock()
		jumps = append(jumps, jumpCall{path: path, line: line, endLine: endLine})
		jumpMu.Unlock()
	})
	defer setTimelineRichJumpHook(nil)

	lastJump := func() (jumpCall, bool) {
		jumpMu.Lock()
		defer jumpMu.Unlock()
		if len(jumps) == 0 {
			return jumpCall{}, false
		}
		return jumps[len(jumps)-1], true
	}
	clearJumps := func() {
		jumpMu.Lock()
		jumps = nil
		jumpMu.Unlock()
	}

	t.Run("read_file JSON unwraps cleanly, jumps Sidecar with line range, and toggles raw JSON", func(t *testing.T) {
		ui.TakeTurn(t)
		clearJumps()
		st, sess := makeSeededStore()
		now := time.Now().UTC()
		readJSON, _ := json.Marshal(map[string]any{
			"content":     "1: package main\n2: func main() {}\n",
			"total_lines": 120,
			"file_size":   4096,
			"truncated":   true,
			"hint":        "Use StartLine=121 to continue reading.",
		})
		fullPath := sess.Workspace + "/cmd/main.go"

		st.SetMessages(sess.AgentID, sess.ID, []api.Message{
			{
				ID:        "u-read",
				AgentID:   sess.AgentID,
				SessionID: sess.ID,
				Role:      "user",
				Kind:      "message",
				Text:      "查看 cmd/main.go 入口代码",
				CreatedAt: now.Add(-2 * time.Minute).Format(time.RFC3339),
			},
			{
				ID:          "tool-read-json",
				AgentID:     sess.AgentID,
				SessionID:   sess.ID,
				Role:        "tool",
				Kind:        "tool",
				Text:        string(readJSON),
				CreatedAt:   now.Add(-90 * time.Second).Format(time.RFC3339),
				CompletedAt: now.Add(-89 * time.Second).Format(time.RFC3339),
				Tool: map[string]any{
					"name":   "read_file",
					"status": "completed",
					"arguments": map[string]any{
						"Path":       fullPath,
						"path":       fullPath,
						"StartLine":  1,
						"start_line": 1,
						"EndLine":    120,
						"end_line":   120,
					},
				},
			},
			{
				ID:          "tool-read-plain",
				AgentID:     sess.AgentID,
				SessionID:   sess.ID,
				Role:        "tool",
				Kind:        "tool",
				Text:        "15: type View struct {\n16: \tstore *state.Store\n17: }",
				CreatedAt:   now.Add(-88 * time.Second).Format(time.RFC3339),
				CompletedAt: now.Add(-87 * time.Second).Format(time.RFC3339),
				Tool: map[string]any{
					"name":   "view_file",
					"status": "completed",
					"arguments": map[string]any{
						"Path":      sess.Workspace + "/internal/chat/view.go",
						"StartLine": 15,
						"EndLine":   45,
					},
				},
			},
			{
				ID:        "a-read",
				AgentID:   sess.AgentID,
				SessionID: sess.ID,
				Role:      "assistant",
				Kind:      "message",
				Text:      "已阅读入口文件。",
				CreatedAt: now.Add(-80 * time.Second).Format(time.RFC3339),
			},
		}, "")

		var openedTab state.SidecarTab
		v := New(st, nil, Callbacks{
			OnOpenSidecar: func(tab state.SidecarTab) {
				openedTab = tab
				st.OpenSidecar(tab)
			},
		})
		tt := ui.NewTester(func() {
			c := ui.Current()
			c.SetTheme(theme.UITheme(false))
			v.Render()
			v.RenderOverlays()
		}, 1280, 900)
		t.Cleanup(tt.Close)
		tt.Frame()
		tt.Frame()

		// Expand timeline pack ("读取 (共 2 项 ...)")
		if err := tt.Click("读取"); err != nil {
			t.Fatalf("expand timeline failed: %v (texts=%v)", err, tt.Texts())
		}
		tt.Frame()

		// Collapsed snippet MUST NOT dump raw {"content":"1: ..."} JSON!
		if tt.HasText(`{"content"`) || tt.HasText(`"total_lines"`) {
			t.Fatalf("collapsed step snippet leaked raw read_file JSON! texts=%v", tt.Texts())
		}
		if !tt.HasText("读取 main.go:1-120") || !tt.HasText("cmd · 共 120 行") {
			t.Fatalf("expected clean collapsed title & summary snippet for read_file, texts=%v", tt.Texts())
		}
		if !tt.HasText("读取 view.go:15-45") || !tt.HasText("internal/chat") {
			t.Fatalf("expected clean collapsed title & relative dir for plain view_file, texts=%v", tt.Texts())
		}

		// Expand read_file JSON step
		if err := tt.Click("读取 main.go:1-120"); err != nil {
			t.Fatalf("click read_file step failed: %v", err)
		}
		tt.Frame()

		for _, want := range []string{
			"main.go",
			":1-120",
			"共 120 行",
			"部分截断",
			"打开文件",
			"JSON",
			"1: package main",
			"2: func main() {}",
			"Use StartLine=121 to continue reading.",
		} {
			if !tt.HasText(want) {
				t.Fatalf("expanded read_file card missing %q, texts=%v", want, tt.Texts())
			}
		}
		if tt.HasText(`{"content"`) {
			t.Fatalf("expanded read_file card must unwrap JSON envelope instead of dumping raw JSON! texts=%v", tt.Texts())
		}

		// Click filename -> triggers Sidecar jump to lines 1..120!
		if err := tt.Click("打开文件名 main.go"); err != nil {
			t.Fatalf("click filename failed: %v (texts=%v)", err, tt.Texts())
		}
		tt.Frame()
		if openedTab != state.SidecarFiles {
			t.Fatalf("expected SidecarFiles opened on filename click, got %q", openedTab)
		}
		var selPath string
		st.Read(func(s *state.State) { selPath = s.Sidecar.SelectedFilePath })
		if selPath != fullPath {
			t.Fatalf("SelectedFilePath = %q, want %q", selPath, fullPath)
		}
		if jc, ok := lastJump(); !ok || jc.path != fullPath || jc.line != 1 || jc.endLine != 120 {
			t.Fatalf("filename jump = %+v (ok=%v), want (%q, 1, 120)", jc, ok, fullPath)
		}

		// Click [打开文件] button -> also triggers Sidecar jump to lines 1..120!
		clearJumps()
		if err := tt.Click("打开文件 main.go"); err != nil {
			t.Fatalf("click 打开文件 button failed: %v", err)
		}
		tt.Frame()
		if jc, ok := lastJump(); !ok || jc.path != fullPath || jc.line != 1 || jc.endLine != 120 {
			t.Fatalf("打开文件 jump = %+v (ok=%v), want (%q, 1, 120)", jc, ok, fullPath)
		}

		// Click [JSON] -> switches to raw JSON view; click [返回视图] -> returns!
		if err := tt.Click("查看原始 JSON tool-read-json"); err != nil {
			t.Fatalf("click JSON toggle failed: %v (texts=%v)", err, tt.Texts())
		}
		tt.Frame()
		if !tt.HasText("原始数据") || !tt.HasText("返回视图") || !tt.HasText(`"content"`) {
			t.Fatalf("expected raw JSON debug view after clicking JSON, texts=%v", tt.Texts())
		}
		if err := tt.Click("返回视图 tool-read-json"); err != nil {
			t.Fatalf("click 返回视图 failed: %v", err)
		}
		tt.Frame()
		if tt.HasText("原始数据") || !tt.HasText("打开文件") || !tt.HasText("1: package main") {
			t.Fatalf("expected rich read_file view restored after 返回视图, texts=%v", tt.Texts())
		}

		// Also expand plain-text view_file and verify Sidecar line jump!
		clearJumps()
		if err := tt.Click("读取 view.go:15-45"); err != nil {
			t.Fatalf("click plain view_file step failed: %v", err)
		}
		tt.Frame()
		if !tt.HasText(":15-45") || !tt.HasText("15: type View struct {") {
			t.Fatalf("plain view_file card missing expected content, texts=%v", tt.Texts())
		}
		if err := tt.Click("打开文件 view.go"); err != nil {
			t.Fatalf("click plain view_file 打开文件 failed: %v", err)
		}
		tt.Frame()
		wantPlainPath := sess.Workspace + "/internal/chat/view.go"
		if jc, ok := lastJump(); !ok || jc.path != wantPlainPath || jc.line != 15 || jc.endLine != 45 {
			t.Fatalf("plain view_file jump = %+v (ok=%v), want (%q, 15, 45)", jc, ok, wantPlainPath)
		}
	})

	t.Run("search_files JSON and plain-text grep render clickable file:line rows", func(t *testing.T) {
		ui.TakeTurn(t)
		clearJumps()
		st, sess := makeSeededStore()
		now := time.Now().UTC()

		searchMatchesJSON, _ := json.Marshal(map[string]any{
			"total_count": 11,
			"matches": []map[string]any{
				{
					"path":    "internal/features/chat/stream.go",
					"line":    805,
					"content": "step.ToolPayload = extractToolPayloadMap(m.Tool)",
				},
			},
			"truncated": true,
			"_hint":     "Results truncated. Use offset=10 to see more.",
		})
		searchGroupedJSON, _ := json.Marshal(map[string]any{
			"total_count":  2,
			"matches_text": "backend/src/bot_groups.py\n 101: request.app.state\n 108: return bot_groups",
		})

		st.SetMessages(sess.AgentID, sess.ID, []api.Message{
			{
				ID:        "u-s",
				AgentID:   sess.AgentID,
				SessionID: sess.ID,
				Role:      "user",
				Kind:      "message",
				Text:      "搜索 ToolPayload 引用",
				CreatedAt: now.Add(-2 * time.Minute).Format(time.RFC3339),
			},
			{
				ID:          "tool-search-json",
				AgentID:     sess.AgentID,
				SessionID:   sess.ID,
				Role:        "tool",
				Kind:        "tool",
				Text:        string(searchMatchesJSON),
				CreatedAt:   now.Add(-90 * time.Second).Format(time.RFC3339),
				CompletedAt: now.Add(-89 * time.Second).Format(time.RFC3339),
				Tool: map[string]any{
					"name":   "search_files",
					"status": "completed",
					"arguments": map[string]any{
						"query": "ToolPayload",
					},
				},
			},
			{
				ID:          "tool-search-grouped",
				AgentID:     sess.AgentID,
				SessionID:   sess.ID,
				Role:        "tool",
				Kind:        "tool",
				Text:        string(searchGroupedJSON),
				CreatedAt:   now.Add(-88 * time.Second).Format(time.RFC3339),
				CompletedAt: now.Add(-87 * time.Second).Format(time.RFC3339),
				Tool: map[string]any{
					"name":   "search_files",
					"status": "completed",
					"arguments": map[string]any{
						"pattern": "bot_groups",
					},
				},
			},
			{
				ID:          "tool-grep-plain",
				AgentID:     sess.AgentID,
				SessionID:   sess.ID,
				Role:        "tool",
				Kind:        "tool",
				Text:        "internal/features/chat/timeline.go:203:func (v *View) renderProcessTimeline",
				CreatedAt:   now.Add(-86 * time.Second).Format(time.RFC3339),
				CompletedAt: now.Add(-85 * time.Second).Format(time.RFC3339),
				Tool: map[string]any{
					"name":   "grep_search",
					"status": "completed",
					"arguments": map[string]any{
						"Query": "renderProcessTimeline",
					},
				},
			},
			{
				ID:        "a-s",
				AgentID:   sess.AgentID,
				SessionID: sess.ID,
				Role:      "assistant",
				Kind:      "message",
				Text:      "已定位全部引用。",
				CreatedAt: now.Add(-80 * time.Second).Format(time.RFC3339),
			},
		}, "")

		var openedTab state.SidecarTab
		v := New(st, nil, Callbacks{
			OnOpenSidecar: func(tab state.SidecarTab) {
				openedTab = tab
				st.OpenSidecar(tab)
			},
		})
		tt := ui.NewTester(func() {
			c := ui.Current()
			c.SetTheme(theme.UITheme(false))
			v.Render()
			v.RenderOverlays()
		}, 1280, 960)
		t.Cleanup(tt.Close)
		tt.Frame()
		tt.Frame()

		// Expand timeline pack ("搜索 (共 3 项 ...)")
		if err := tt.Click("搜索"); err != nil {
			t.Fatalf("expand search timeline failed: %v", err)
		}
		tt.Frame()
		if !tt.HasText("共 11 项匹配 · 已截断") {
			t.Fatalf("expected clean match count snippet in collapsed step row, texts=%v", tt.Texts())
		}
		if tt.HasText(`"total_count"`) {
			t.Fatalf("collapsed search snippet leaked raw JSON, texts=%v", tt.Texts())
		}

		// 1. Expand JSON matches search_files step & click match row
		if err := tt.Click("搜索 “ToolPayload”"); err != nil {
			t.Fatalf("click tool-search-json failed: %v", err)
		}
		tt.Frame()
		for _, want := range []string{"搜索结果", "ToolPayload", "共 11 项", "已截断", "stream.go:805", "Results truncated. Use offset=10 to see more."} {
			if !tt.HasText(want) {
				t.Fatalf("search_files JSON card missing %q, texts=%v", want, tt.Texts())
			}
		}
		if err := tt.Click("打开搜索结果 stream.go:805"); err != nil {
			t.Fatalf("click stream.go:805 row failed: %v", err)
		}
		tt.Frame()
		if openedTab != state.SidecarFiles {
			t.Fatalf("expected SidecarFiles opened, got %q", openedTab)
		}
		if jc, ok := lastJump(); !ok || jc.path != "internal/features/chat/stream.go" || jc.line != 805 || jc.endLine != 0 {
			t.Fatalf("search matches jump = %+v (ok=%v), want (internal/features/chat/stream.go, 805, 0)", jc, ok)
		}

		// 2. Expand path-grouped matches_text search_files step & click bot_groups.py:101
		clearJumps()
		if err := tt.Click("搜索 “bot_groups”"); err != nil {
			t.Fatalf("click tool-search-grouped failed: %v", err)
		}
		tt.Frame()
		if !tt.HasText("bot_groups.py:101") || !tt.HasText("request.app.state") {
			t.Fatalf("path-grouped search card missing expected match row, texts=%v", tt.Texts())
		}
		if err := tt.Click("打开搜索结果 bot_groups.py:101"); err != nil {
			t.Fatalf("click bot_groups.py:101 row failed: %v", err)
		}
		tt.Frame()
		if jc, ok := lastJump(); !ok || jc.path != "backend/src/bot_groups.py" || jc.line != 101 {
			t.Fatalf("grouped search jump = %+v (ok=%v), want (backend/src/bot_groups.py, 101, 0)", jc, ok)
		}

		// 3. Expand plain-text grep_search step & click timeline.go:203
		clearJumps()
		if err := tt.Click("搜索 “renderProcessTimeline”"); err != nil {
			t.Fatalf("click tool-grep-plain failed: %v", err)
		}
		tt.Frame()
		if !tt.HasText("timeline.go:203") {
			t.Fatalf("plain-text grep card missing clickable timeline.go:203 row, texts=%v", tt.Texts())
		}
		if err := tt.Click("打开搜索结果 timeline.go:203"); err != nil {
			t.Fatalf("click timeline.go:203 row failed: %v", err)
		}
		tt.Frame()
		if jc, ok := lastJump(); !ok || jc.path != "internal/features/chat/timeline.go" || jc.line != 203 {
			t.Fatalf("plain grep jump = %+v (ok=%v), want (internal/features/chat/timeline.go, 203, 0)", jc, ok)
		}
	})

	t.Run("list_dir, invoke_subagent Chinese parameter card, and image preview JSON toggle", func(t *testing.T) {
		ui.TakeTurn(t)
		clearJumps()
		tmpDir := t.TempDir()
		imgPath := filepath.Join(tmpDir, "card_shot.png")
		if err := os.WriteFile(imgPath, makeTinyPNG(t), 0o644); err != nil {
			t.Fatalf("write png: %v", err)
		}

		st, sess := makeSeededStore()
		now := time.Now().UTC()
		dirOut := "{\"name\":\"chat\",\"isDir\":true}\n{\"name\":\"timeline_rich.go\",\"sizeBytes\":\"24576\"}"
		st.SetMessages(sess.AgentID, sess.ID, []api.Message{
			{
				ID:        "u-misc",
				AgentID:   sess.AgentID,
				SessionID: sess.ID,
				Role:      "user",
				Kind:      "message",
				Text:      "检查目录、子代理参数与截图",
				CreatedAt: now.Add(-2 * time.Minute).Format(time.RFC3339),
			},
			{
				ID:          "tool-dir",
				AgentID:     sess.AgentID,
				SessionID:   sess.ID,
				Role:        "tool",
				Kind:        "tool",
				Text:        dirOut,
				CreatedAt:   now.Add(-90 * time.Second).Format(time.RFC3339),
				CompletedAt: now.Add(-89 * time.Second).Format(time.RFC3339),
				Tool: map[string]any{
					"name":   "list_dir",
					"status": "completed",
					"arguments": map[string]any{
						"DirectoryPath": sess.Workspace + "/internal/features",
					},
				},
			},
			{
				ID:          "tool-sub",
				AgentID:     sess.AgentID,
				SessionID:   sess.ID,
				Role:        "tool",
				Kind:        "tool",
				Text:        "",
				CreatedAt:   now.Add(-88 * time.Second).Format(time.RFC3339),
				CompletedAt: now.Add(-87 * time.Second).Format(time.RFC3339),
				Tool: map[string]any{
					"name":   "invoke_subagent",
					"status": "completed",
					"arguments": map[string]any{
						"Role":              "Codebase Researcher",
						"TypeName":          "research",
						"Prompt":            "Inspect auth flow",
						"WaitMsBeforeAsync": 5000,
					},
				},
			},
			{
				ID:          "tool-img",
				AgentID:     sess.AgentID,
				SessionID:   sess.ID,
				Role:        "tool",
				Kind:        "tool",
				Text:        "Showing binary file of type image/png",
				CreatedAt:   now.Add(-86 * time.Second).Format(time.RFC3339),
				CompletedAt: now.Add(-85 * time.Second).Format(time.RFC3339),
				Tool: map[string]any{
					"name":   "read_file",
					"status": "completed",
					"arguments": map[string]any{
						"Path": imgPath,
						"path": imgPath,
					},
				},
			},
			{
				ID:        "a-misc",
				AgentID:   sess.AgentID,
				SessionID: sess.ID,
				Role:      "assistant",
				Kind:      "message",
				Text:      "检查完毕。",
				CreatedAt: now.Add(-80 * time.Second).Format(time.RFC3339),
			},
		}, "")

		v := New(st, nil, Callbacks{})
		tt := ui.NewTester(func() {
			c := ui.Current()
			c.SetTheme(theme.UITheme(false))
			v.Render()
			v.RenderOverlays()
		}, 1280, 1020)
		t.Cleanup(tt.Close)
		tt.Frame()
		tt.Frame()

		// Expand timeline pack
		if err := tt.Click("读取"); err != nil {
			t.Fatalf("expand timeline failed: %v (texts=%v)", err, tt.Texts())
		}
		tt.Frame()

		// 1. Expand list_dir
		if err := tt.Click("浏览目录 features"); err != nil {
			t.Fatalf("click list_dir step failed: %v (texts=%v)", err, tt.Texts())
		}
		tt.Frame()
		for _, want := range []string{"目录内容", "共 2 项", "chat/", "timeline_rich.go", "24.0 KB"} {
			if !tt.HasText(want) {
				t.Fatalf("list_dir card missing %q, texts=%v", want, tt.Texts())
			}
		}
		if err := tt.Click("打开目录项 timeline_rich.go"); err != nil {
			t.Fatalf("click list_dir file entry failed: %v", err)
		}
		tt.Frame()
		if jc, ok := lastJump(); !ok || !strings.HasSuffix(jc.path, "/internal/features/timeline_rich.go") {
			t.Fatalf("list_dir file click jump = %+v (ok=%v)", jc, ok)
		}

		// 2. Expand invoke_subagent parameter card
		if err := tt.Click("子代理 Codebase Researcher"); err != nil {
			t.Fatalf("click invoke_subagent step failed: %v (texts=%v)", err, tt.Texts())
		}
		tt.Frame()
		for _, want := range []string{"调用参数", "角色", "Codebase Researcher", "类型", "research", "提示词", "Inspect auth flow"} {
			if !tt.HasText(want) {
				t.Fatalf("invoke_subagent card missing %q, texts=%v", want, tt.Texts())
			}
		}
		if tt.HasText("WaitMsBeforeAsync") {
			t.Fatalf("WaitMsBeforeAsync must be dropped in deduplicated parameter card, texts=%v", tt.Texts())
		}

		// Toggle raw JSON on invoke_subagent -> shows raw WaitMsBeforeAsync, then toggle back!
		if err := tt.Click("查看原始 JSON tool-sub"); err != nil {
			t.Fatalf("click invoke_subagent JSON button failed: %v", err)
		}
		tt.Frame()
		if !tt.HasText("原始数据") || !tt.HasText(`"WaitMsBeforeAsync"`) {
			t.Fatalf("expected raw payload JSON on invoke_subagent raw view, texts=%v", tt.Texts())
		}
		if err := tt.Click("返回视图 tool-sub"); err != nil {
			t.Fatalf("click invoke_subagent 返回视图 failed: %v", err)
		}
		tt.Frame()

		// 3. Expand image preview step & verify [JSON] toggle works on #1 image preview!
		if err := tt.Click("查看图片 card_shot.png"); err != nil {
			t.Fatalf("click image preview step failed: %v", err)
		}
		tt.Frame()
		if err := tt.Click("查看原始 JSON tool-img"); err != nil {
			t.Fatalf("click image preview JSON toggle failed: %v (texts=%v)", err, tt.Texts())
		}
		tt.Frame()
		if !tt.HasText("原始数据") || !tt.HasText(`"Path"`) {
			t.Fatalf("expected raw JSON view from image preview card, texts=%v", tt.Texts())
		}
		if err := tt.Click("返回视图 tool-img"); err != nil {
			t.Fatalf("click image preview 返回视图 failed: %v", err)
		}
		tt.Frame()
	})
}

func TestTimelineRichVisualSnapshot(t *testing.T) {
	ui.TakeTurn(t)
	st, sess := makeSeededStore()
	now := time.Now().UTC()

	readJSON, _ := json.Marshal(map[string]any{
		"content": "1: package chat\n" +
			"2: \n" +
			"3: func (v *View) renderTimelineStepDetail(c *ui.Context, step state.ProcessStep) {\n" +
			"4: \t// Unwrap JSON envelopes and render 1:1 WebView rich tool cards\n" +
			"5: }",
		"total_lines": 120,
		"file_size":   4280,
		"truncated":   true,
		"hint":        "仅显示前 120 行，使用 StartLine=121 继续读取。",
	})
	searchJSON, _ := json.Marshal(map[string]any{
		"total_count": 6,
		"matches": []map[string]any{
			{
				"path":    "internal/features/chat/stream.go",
				"line":    805,
				"content": "step.ToolPayload = extractToolPayloadMap(m.Tool)",
			},
			{
				"path":    "internal/features/chat/timeline.go",
				"line":    511,
				"content": "v.renderTimelineStepDetail(c, p, snap, stepKey, step, sm.isThinking)",
			},
		},
		"truncated": true,
		"_hint":     "已截断后续匹配，可使用更精确的目录范围过滤。",
	})
	dirOut := "{\"name\":\"chat\",\"isDir\":true}\n{\"name\":\"timeline_rich.go\",\"sizeBytes\":\"26420\"}\n{\"name\":\"timeline_rich_test.go\",\"sizeBytes\":\"15840\"}"

	st.SetMessages(sess.AgentID, sess.ID, []api.Message{
		{
			ID:        "u-vis-1",
			AgentID:   sess.AgentID,
			SessionID: sess.ID,
			Role:      "user",
			Kind:      "message",
			Text:      "请按 ToolOutputBlock.tsx 1:1 对齐时间线工具卡片渲染",
			CreatedAt: now.Add(-3 * time.Minute).Format(time.RFC3339),
		},
		{
			ID:          "vis-read",
			AgentID:     sess.AgentID,
			SessionID:   sess.ID,
			Role:        "tool",
			Kind:        "tool",
			Text:        string(readJSON),
			CreatedAt:   now.Add(-120 * time.Second).Format(time.RFC3339),
			CompletedAt: now.Add(-118 * time.Second).Format(time.RFC3339),
			Tool: map[string]any{
				"name":   "read_file",
				"status": "completed",
				"arguments": map[string]any{
					"Path":       sess.Workspace + "/internal/features/chat/timeline_rich.go",
					"path":       sess.Workspace + "/internal/features/chat/timeline_rich.go",
					"StartLine":  1,
					"start_line": 1,
					"EndLine":    120,
					"end_line":   120,
				},
			},
		},
		{
			ID:          "vis-search",
			AgentID:     sess.AgentID,
			SessionID:   sess.ID,
			Role:        "tool",
			Kind:        "tool",
			Text:        string(searchJSON),
			CreatedAt:   now.Add(-115 * time.Second).Format(time.RFC3339),
			CompletedAt: now.Add(-113 * time.Second).Format(time.RFC3339),
			Tool: map[string]any{
				"name":   "search_files",
				"status": "completed",
				"arguments": map[string]any{
					"query":         "renderTimelineStepDetail",
					"DirectoryPath": sess.Workspace + "/internal/features/chat",
				},
			},
		},
		{
			ID:          "vis-dir",
			AgentID:     sess.AgentID,
			SessionID:   sess.ID,
			Role:        "tool",
			Kind:        "tool",
			Text:        dirOut,
			CreatedAt:   now.Add(-110 * time.Second).Format(time.RFC3339),
			CompletedAt: now.Add(-109 * time.Second).Format(time.RFC3339),
			Tool: map[string]any{
				"name":   "list_dir",
				"status": "completed",
				"arguments": map[string]any{
					"DirectoryPath": sess.Workspace + "/internal/features",
				},
			},
		},
		{
			ID:          "vis-sub",
			AgentID:     sess.AgentID,
			SessionID:   sess.ID,
			Role:        "tool",
			Kind:        "tool",
			Text:        "",
			CreatedAt:   now.Add(-105 * time.Second).Format(time.RFC3339),
			CompletedAt: now.Add(-103 * time.Second).Format(time.RFC3339),
			Tool: map[string]any{
				"name":   "invoke_subagent",
				"status": "completed",
				"arguments": map[string]any{
					"Role":              "Codebase Researcher",
					"TypeName":          "research",
					"Prompt":            "核对 ToolOutputBlock.tsx 中搜索结果、文件读取、目录列表与参数卡片的交互一致性",
					"Model":             "gemini-neon-xhigh",
					"WaitMsBeforeAsync": 5000,
				},
			},
		},
		{
			ID:        "a-vis-1",
			AgentID:   sess.AgentID,
			SessionID: sess.ID,
			Role:      "assistant",
			Kind:      "message",
			Text:      "已完成全部 6 类工具步骤富文本卡片渲染与交互对齐。",
			CreatedAt: now.Add(-90 * time.Second).Format(time.RFC3339),
		},
	}, "")

	v := New(st, nil, Callbacks{})
	// Pre-expand the timeline and all 4 rich tool cards for a crisp visual verification snapshot!
	tlID := "tl-a-vis-1"
	v.expandedTimelines[tlID] = true
	v.expandedSteps[tlID+"::vis-read"] = true
	v.expandedSteps[tlID+"::vis-search"] = true
	v.expandedSteps[tlID+"::vis-dir"] = true
	v.expandedSteps[tlID+"::vis-sub"] = true

	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.BindWindowTheme(c, st.DarkSig())
		v.Render()
		v.RenderOverlays()
	}, 1360, 1180)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	for _, want := range []string{
		"timeline_rich.go",
		":1-120",
		"打开文件",
		"搜索结果",
		"stream.go:805",
		"目录内容",
		"调用参数",
		"Codebase Researcher",
	} {
		if !tt.HasText(want) {
			t.Fatalf("visual snapshot missing %q, texts=%v", want, tt.Texts())
		}
	}

	if dir := os.Getenv("ASTRORDER_VERIFY_SHOT_DIR"); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err == nil {
			outPath := filepath.Join(dir, "verify_timeline_rich_tool_cards.png")
			f, err := os.Create(outPath)
			if err != nil {
				t.Fatalf("create snapshot %s: %v", outPath, err)
			}
			if err := png.Encode(f, tt.Image()); err != nil {
				_ = f.Close()
				t.Fatalf("encode snapshot: %v", err)
			}
			_ = f.Close()
		} else {
			t.Logf("skip snapshot write to non-writable dir %q: %v", dir, err)
		}
	}

	// Also verify Dark mode renders cleanly without panics.
	st.SetDark(true)
	tt.SetDark(true)
	tt.Frame()
	if !tt.HasText("timeline_rich.go") || !tt.HasText("调用参数") {
		t.Fatalf("dark mode visual render missing expected rich tool cards, texts=%v", tt.Texts())
	}
}
