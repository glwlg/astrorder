package mobile

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

func makeMobileTestPNG(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 12, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 12; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestMobileProcessStepExtractionAndReadFileJSONUnwrap(t *testing.T) {
	t.Run("read_file_regular_json_unwrap", func(t *testing.T) {
		step := mobMessageToProcessStep(api.Message{
			ID:     "m-read-json",
			Kind:   "tool",
			Role:   "tool",
			Text:   `{"content":"1: hello","total_lines":1}`,
			Tool: map[string]any{
				"name":   "read_file",
				"status": "completed",
				"arguments": map[string]any{
					"Path":      "/workspace/astrorder/main.go",
					"StartLine": 1,
					"EndLine":   10,
				},
			},
		}, false)

		if step.Title != "读取 main.go:1-10" {
			t.Fatalf("Title = %q, want %q", step.Title, "读取 main.go:1-10")
		}
		if step.ImagePath != "" {
			t.Fatalf("expected empty ImagePath for .go file, got %q", step.ImagePath)
		}
		if step.Detail != "1: hello" {
			t.Fatalf("Detail = %q, want %q", step.Detail, "1: hello")
		}
	})

	t.Run("read_file_json_wrapped_binary_image_placeholder", func(t *testing.T) {
		step := mobMessageToProcessStep(api.Message{
			ID:   "m-read-bin-json",
			Kind: "tool",
			Role: "tool",
			Text: `{"content":"Showing binary file of type image/png"}`,
			Tool: map[string]any{
				"name":      "read_file",
				"arguments": map[string]any{"Path": "/tmp/wrapped.png"},
			},
		}, false)
		if step.Title != "查看图片 wrapped.png" || step.ImagePath != "/tmp/wrapped.png" {
			t.Fatalf("unexpected step = %+v", step)
		}
		if !mobIsBinaryImagePlaceholder(step.Detail) {
			t.Fatalf("expected unwrapped Detail to match binary image placeholder, got %q", step.Detail)
		}
	})

	t.Run("image_extraction_across_tool_shapes_and_attachments", func(t *testing.T) {
		cases := []struct {
			name      string
			msg       api.Message
			wantTitle string
			wantPath  string
			wantQ     string
		}{
			{
				name: "read_file_arguments_png",
				msg: api.Message{
					ID:   "m1",
					Kind: "tool",
					Text: "Showing binary file of type image/png",
					Tool: map[string]any{
						"name":      "read_file",
						"arguments": map[string]any{"Path": "/tmp/shot.png"},
					},
				},
				wantTitle: "查看图片 shot.png",
				wantPath:  "/tmp/shot.png",
			},
			{
				name: "fileRead_payload_webp",
				msg: api.Message{
					ID:   "m2",
					Kind: "tool",
					Tool: map[string]any{
						"name":    "fileRead",
						"payload": map[string]any{"path": `C:\shots\card.webp`},
					},
				},
				wantTitle: "查看图片 card.webp",
				wantPath:  `C:\shots\card.webp`,
			},
			{
				name: "view_file_json_string_input_jpg",
				msg: api.Message{
					ID:   "m3",
					Kind: "tool",
					Tool: map[string]any{
						"name":  "view_file",
						"input": `{"AbsolutePath":"/data/banner.JPG"}`,
					},
				},
				wantTitle: "查看图片 banner.JPG",
				wantPath:  "/data/banner.JPG",
			},
			{
				name: "read_top_level_tool_gif",
				msg: api.Message{
					ID:   "m4",
					Kind: "tool",
					Tool: map[string]any{
						"name": "read",
						"path": "/var/anim.gif",
					},
				},
				wantTitle: "查看图片 anim.gif",
				wantPath:  "/var/anim.gif",
			},
			{
				name: "imageView_bmp",
				msg: api.Message{
					ID:   "m5",
					Kind: "tool",
					Tool: map[string]any{
						"name":      "imageView",
						"arguments": map[string]any{"image_path": "/tmp/diagram.bmp"},
					},
				},
				wantTitle: "查看图片 diagram.bmp",
				wantPath:  "/tmp/diagram.bmp",
			},
			{
				name: "vision_analyze_with_question",
				msg: api.Message{
					ID:   "m6",
					Kind: "tool",
					Text: "检测到柱状图最高峰为 98。",
					Tool: map[string]any{
						"name": "vision_analyze",
						"arguments": map[string]any{
							"image_url": "https://cdn.example.com/metrics.jpeg?v=2",
							"question":  "最高峰是多少？",
						},
					},
				},
				wantTitle: "视觉分析 metrics.jpeg",
				wantPath:  "https://cdn.example.com/metrics.jpeg?v=2",
				wantQ:     "最高峰是多少？",
			},
			{
				name: "attachments_image_fallback",
				msg: api.Message{
					ID:   "m7",
					Kind: "tool",
					Tool: map[string]any{
						"name": "image_view",
					},
					Attachments: []api.Attachment{
						{
							ID:        "att-img-1",
							Name:      "captured.png",
							MediaType: "image/png",
							URL:       "/api/v1/attachments/att-img-1",
						},
					},
				},
				wantTitle: "查看图片 captured.png",
				wantPath:  "/api/v1/attachments/att-img-1",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				step := mobMessageToProcessStep(tc.msg, false)
				if step.Title != tc.wantTitle {
					t.Errorf("Title = %q, want %q", step.Title, tc.wantTitle)
				}
				if step.ImagePath != tc.wantPath {
					t.Errorf("ImagePath = %q, want %q", step.ImagePath, tc.wantPath)
				}
				if step.ImageQuestion != tc.wantQ {
					t.Errorf("ImageQuestion = %q, want %q", step.ImageQuestion, tc.wantQ)
				}
			})
		}
	})
}

func TestMobileTimelineReadFileImagePreviewLightboxAndJSONUnwrap(t *testing.T) {
	t.Run("local_file_png_preview_suppresses_boilerplate_and_opens_lightbox", func(t *testing.T) {
		tmpDir := t.TempDir()
		imgPath := filepath.Join(tmpDir, "ios_timeline_verify.png")
		pngBytes := makeMobileTestPNG(t, color.RGBA{R: 234, G: 88, B: 12, A: 255})
		if err := os.WriteFile(imgPath, pngBytes, 0o644); err != nil {
			t.Fatalf("write temp png: %v", err)
		}

		st := state.NewStore()
		sess := api.Session{
			ID:        "sess-mob-img",
			AgentID:   "agy-local",
			Title:     "移动端时间线图片预览测试",
			Workspace: tmpDir,
			Status:    "idle",
		}
		now := time.Now().UTC()
		st.ApplyBootstrap(api.BootstrapPayload{
			Agents:   []api.Agent{{ID: "agy-local", Name: "Antigravity", Kind: "antigravity", Status: "ready"}},
			Sessions: []api.Session{sess},
		})
		st.SetActiveSession(sess.AgentID, sess.ID)
		st.SetMessages(sess.AgentID, sess.ID, []api.Message{
			{
				ID:        "m-u1",
				AgentID:   sess.AgentID,
				SessionID: sess.ID,
				Role:      "user",
				Kind:      "message",
				Text:      "查看截图与 hello.go",
				CreatedAt: now.Add(-2 * time.Minute).Format(time.RFC3339),
			},
			{
				ID:          "m-tool-img",
				AgentID:     sess.AgentID,
				SessionID:   sess.ID,
				Role:        "tool",
				Kind:        "tool",
				Text:        "Showing binary file of type image/png",
				CreatedAt:   now.Add(-90 * time.Second).Format(time.RFC3339),
				CompletedAt: now.Add(-89 * time.Second).Format(time.RFC3339),
				Tool: map[string]any{
					"name":   "read_file",
					"status": "completed",
					"arguments": map[string]any{
						"Path": imgPath,
					},
				},
			},
			{
				ID:          "m-tool-code",
				AgentID:     sess.AgentID,
				SessionID:   sess.ID,
				Role:        "tool",
				Kind:        "tool",
				Text:        `{"content":"1: hello"}`,
				CreatedAt:   now.Add(-85 * time.Second).Format(time.RFC3339),
				CompletedAt: now.Add(-84 * time.Second).Format(time.RFC3339),
				Tool: map[string]any{
					"name":   "read_file",
					"status": "completed",
					"arguments": map[string]any{
						"Path": filepath.Join(tmpDir, "hello.go"),
					},
				},
			},
			{
				ID:        "m-a1",
				AgentID:   sess.AgentID,
				SessionID: sess.ID,
				Role:      "assistant",
				Kind:      "message",
				Text:      "已核对完成。",
				CreatedAt: now.Add(-80 * time.Second).Format(time.RFC3339),
			},
		}, "")

		app := NewMobileApp(st, nil, ServerConfig{})
		tt := newIPhone15ProTester(t, app)

		// Expand the timeline strip ("读取 (2 项)")
		fingerTap(t, tt, "读取 (2 项)")

		// Wait for async local PNG thumbnail decode
		waitUntil(t, tt, 3*time.Second, func() bool {
			return tt.HasText("大图") && !tt.HasText("加载图片预览…")
		})

		if !tt.HasText("查看图片 ios_timeline_verify.png") {
			t.Fatalf("expected clean Chinese image read_file title, texts=%v", tt.Texts())
		}
		if tt.HasText("Showing binary file of type image/png") {
			t.Fatalf("expected boilerplate 'Showing binary file of type image/png' suppressed, texts=%v", tt.Texts())
		}
		if !tt.HasText("读取 hello.go") || !tt.HasText("1: hello") {
			t.Fatalf("expected unwrapped read_file content '1: hello' with title '读取 hello.go', texts=%v", tt.Texts())
		}
		if tt.HasText(`{"content":"1: hello"}`) {
			t.Fatalf("expected raw JSON envelope unwrapped, texts=%v", tt.Texts())
		}

		// Verify the rendered thumbnail pixels inside the preview stage actually contain our orange PNG!
		stageRect, ok := tt.Find("预览图片 ios_timeline_verify.png")
		if !ok || stageRect.W <= 0 || stageRect.H <= 0 {
			t.Fatalf("expected preview stage element with non-zero bounds, got %+v (ok=%v)", stageRect, ok)
		}
		frameImg := tt.Image()
		foundOrange := false
		for y := int(stageRect.Y); y < int(stageRect.Y+stageRect.H) && !foundOrange; y++ {
			for x := int(stageRect.X); x < int(stageRect.X+stageRect.W); x++ {
				if x < 0 || y < 0 || x >= frameImg.Bounds().Dx() || y >= frameImg.Bounds().Dy() {
					continue
				}
				r, g, b, _ := frameImg.At(x, y).RGBA()
				if r>>8 > 200 && g>>8 > 60 && g>>8 < 120 && b>>8 < 40 {
					foundOrange = true
					break
				}
			}
		}
		if !foundOrange {
			t.Fatalf("expected orange PNG pixels rendered inside mobile timeline preview stage %+v", stageRect)
		}

		// Tap the thumbnail stage to open mobile Lightbox zoom
		fingerTap(t, tt, "预览图片 ios_timeline_verify.png")

		var lb state.LightboxState
		st.Read(func(s *state.State) {
			lb = s.Lightbox
		})
		if !lb.Open {
			t.Fatalf("expected mobile Lightbox to open after tapping thumbnail")
		}
		if len(lb.Images) != 1 || lb.Images[0].Name != "ios_timeline_verify.png" {
			t.Fatalf("unexpected Lightbox images: %+v", lb.Images)
		}
		if len(lb.Images[0].Bytes) == 0 {
			t.Fatalf("expected Lightbox image bytes populated from mobile cache")
		}
		if !tt.HasText("1 / 1") {
			t.Fatalf("expected Lightbox overlay counter rendered on mobile viewport, texts=%v", tt.Texts())
		}
	})

	t.Run("remote_files_raw_connection_id_vision_question_and_data_uri", func(t *testing.T) {
		pngBytes := makeMobileTestPNG(t, color.RGBA{R: 37, G: 99, B: 235, A: 255})
		dataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)

		var (
			mu         sync.Mutex
			rawPath    string
			rawSessID  string
			rawConnID  string
			httpImgHit bool
		)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v1/files/raw":
				mu.Lock()
				rawPath = r.URL.Query().Get("path")
				rawSessID = r.URL.Query().Get("session_id")
				rawConnID = r.URL.Query().Get("connection_id")
				mu.Unlock()
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write(pngBytes)
			case "/assets/remote_chart.png":
				mu.Lock()
				httpImgHit = true
				mu.Unlock()
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write(pngBytes)
			default:
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"ok":true}`))
			}
		}))
		defer srv.Close()

		st := state.NewStore()
		sess := api.Session{
			ID:           "sess-ssh-9",
			AgentID:      "agy-ssh",
			ConnectionID: "conn-ssh-prod",
			Title:        "远程视觉排查",
			Workspace:    "/remote/proj",
			Status:       "idle",
		}
		now := time.Now().UTC()
		st.ApplyBootstrap(api.BootstrapPayload{
			Agents:   []api.Agent{{ID: "agy-ssh", Name: "Remote Agy", Kind: "antigravity", Status: "ready"}},
			Sessions: []api.Session{sess},
		})
		st.SetActiveSession(sess.AgentID, sess.ID)
		st.SetMessages(sess.AgentID, sess.ID, []api.Message{
			{
				ID:        "m-u1",
				AgentID:   sess.AgentID,
				SessionID: sess.ID,
				Role:      "user",
				Kind:      "message",
				Text:      "分析远程截图",
				CreatedAt: now.Add(-2 * time.Minute).Format(time.RFC3339),
			},
			{
				ID:          "m-vision",
				AgentID:     sess.AgentID,
				SessionID:   sess.ID,
				Role:        "tool",
				Kind:        "tool",
				Text:        "图表峰值出现在 14:00 (92%)",
				CreatedAt:   now.Add(-90 * time.Second).Format(time.RFC3339),
				CompletedAt: now.Add(-89 * time.Second).Format(time.RFC3339),
				Tool: map[string]any{
					"name":   "vision_analyze",
					"status": "completed",
					"payload": map[string]any{
						"image_path": "shots/dashboard.png",
						"question":   "图表峰值是多少？",
					},
				},
			},
			{
				ID:          "m-data-uri",
				AgentID:     sess.AgentID,
				SessionID:   sess.ID,
				Role:        "tool",
				Kind:        "tool",
				CreatedAt:   now.Add(-85 * time.Second).Format(time.RFC3339),
				CompletedAt: now.Add(-84 * time.Second).Format(time.RFC3339),
				Tool: map[string]any{
					"name":   "imageView",
					"status": "completed",
					"arguments": map[string]any{
						"image_url": dataURI,
					},
				},
			},
			{
				ID:          "m-http-img",
				AgentID:     sess.AgentID,
				SessionID:   sess.ID,
				Role:        "tool",
				Kind:        "tool",
				CreatedAt:   now.Add(-82 * time.Second).Format(time.RFC3339),
				CompletedAt: now.Add(-81 * time.Second).Format(time.RFC3339),
				Tool: map[string]any{
					"name":   "image_view",
					"status": "completed",
					"input":  `{"image_url":"` + srv.URL + `/assets/remote_chart.png"}`,
				},
			},
			{
				ID:        "m-a1",
				AgentID:   sess.AgentID,
				SessionID: sess.ID,
				Role:      "assistant",
				Kind:      "message",
				Text:      "远程截图已分析。",
				CreatedAt: now.Add(-75 * time.Second).Format(time.RFC3339),
			},
		}, "")

		cl := api.NewClient(api.Config{BaseURL: srv.URL, Token: "tok"})
		app := NewMobileApp(st, cl, ServerConfig{ActiveURL: srv.URL, Token: "tok"})
		tt := newIPhone15ProTester(t, app)

		// Expand timeline strip
		fingerTap(t, tt, "图片 · 读取 (3 项)")

		waitUntil(t, tt, 3*time.Second, func() bool {
			mu.Lock()
			gotRaw := rawPath != ""
			gotHTTP := httpImgHit
			mu.Unlock()
			return gotRaw && gotHTTP && !tt.HasText("加载图片预览…")
		})

		mu.Lock()
		gotPath, gotSID, gotCID := rawPath, rawSessID, rawConnID
		mu.Unlock()
		if gotPath != "/remote/proj/shots/dashboard.png" || gotSID != "sess-ssh-9" || gotCID != "conn-ssh-prod" {
			t.Fatalf("/api/v1/files/raw params = (path=%q, sid=%q, cid=%q), want (/remote/proj/shots/dashboard.png, sess-ssh-9, conn-ssh-prod)",
				gotPath, gotSID, gotCID)
		}
		if !tt.HasText("视觉分析 dashboard.png") {
			t.Fatalf("expected vision_analyze title, texts=%v", tt.Texts())
		}
		if !tt.HasText("问题：图表峰值是多少？") {
			t.Fatalf("expected vision question rendered, texts=%v", tt.Texts())
		}
		if !tt.HasText("图表峰值出现在 14:00 (92%)") {
			t.Fatalf("expected non-boilerplate vision analysis text retained, texts=%v", tt.Texts())
		}
		if !tt.HasText("查看图片 内联图片") {
			t.Fatalf("expected data:image/... step rendered, texts=%v", tt.Texts())
		}

		// Tap the 大图 button on dashboard.png -> opens Lightbox with resolved URL & cached bytes
		fingerTap(t, tt, "放大查看 dashboard.png")
		var lb state.LightboxState
		st.Read(func(s *state.State) {
			lb = s.Lightbox
		})
		if !lb.Open || len(lb.Images) != 1 || lb.Images[0].Name != "dashboard.png" {
			t.Fatalf("expected Lightbox opened for dashboard.png, got %+v", lb)
		}
		if !strings.Contains(lb.Images[0].URL, "/api/v1/files/raw") || !strings.Contains(lb.Images[0].URL, "connection_id=conn-ssh-prod") {
			t.Fatalf("expected resolved /api/v1/files/raw URL with connection_id, got %q", lb.Images[0].URL)
		}
	})
}

func TestMobileSelectSessionPersistsRealReadMarkerAndPreventsResurrection(t *testing.T) {
	var (
		mu             sync.Mutex
		postedBatches  []map[string]api.SessionReadMarker
		serverMarkers  = make(map[string]api.SessionReadMarker)
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/sessions/read-markers" && r.Method == http.MethodPost:
			var req struct {
				Markers map[string]api.SessionReadMarker `json:"markers"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			batchCopy := make(map[string]api.SessionReadMarker, len(req.Markers))
			for k, v := range req.Markers {
				batchCopy[k] = v
				serverMarkers[k] = v
			}
			postedBatches = append(postedBatches, batchCopy)
			respMarkers := make(map[string]api.SessionReadMarker, len(serverMarkers))
			for k, v := range serverMarkers {
				respMarkers[k] = v
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"markers": respMarkers})
		case strings.HasSuffix(r.URL.Path, "/messages"):
			_, _ = w.Write([]byte(`{"items":[],"next_cursor":""}`))
		case strings.HasSuffix(r.URL.Path, "/models"):
			_, _ = w.Write([]byte(`{"items":[]}`))
		case strings.HasSuffix(r.URL.Path, "/commands"):
			_, _ = w.Write([]byte(`{"items":[]}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	activeSess := api.Session{ID: "sess-active", AgentID: "ag-ios", Title: "当前活跃会话", Status: "idle"}
	unreadSess := api.Session{ID: "sess-unread", AgentID: "ag-ios", Title: "后台已完成会话", Status: "idle"}
	fallbackSess := api.Session{ID: "sess-fallback", AgentID: "ag-ios", Title: "无通知记录未读会话", Status: "idle"}
	unreadKey := unreadSess.Key()
	fallbackKey := fallbackSess.Key()

	boot := api.BootstrapPayload{
		Cursor: 200,
		Agents: []api.Agent{{ID: "ag-ios", Name: "Antigravity", Kind: "antigravity", Status: "ready"}},
		Sessions: []api.Session{
			activeSess,
			unreadSess,
			fallbackSess,
		},
		Notifications: []api.EventNotification{
			{
				Cursor:    245,
				Key:       "turn:unread-42",
				Kind:      "task_completed",
				Title:     "会话已完成",
				AgentID:   "ag-ios",
				SessionID: "sess-unread",
			},
		},
	}
	st.ApplyBootstrap(boot)
	st.SetActiveSession(activeSess.AgentID, activeSess.ID)
	// Also seed a session marked unread without a LatestNotifications record to verify fallback key + st.Cursor.
	st.Update(func(s *state.State) {
		s.UnreadSessions[fallbackKey] = true
	})

	var initiallyUnread bool
	st.Read(func(s *state.State) {
		initiallyUnread = s.UnreadSessions[unreadKey]
	})
	if !initiallyUnread {
		t.Fatalf("expected %q initially marked unread from bootstrap notifications", unreadKey)
	}

	cl := api.NewClient(api.Config{BaseURL: srv.URL, Token: "tok"})
	app := NewMobileApp(st, cl, ServerConfig{ActiveURL: srv.URL, Token: "tok"})
	defer app.Stop()

	// 1. Selecting unreadSess must synchronously update st.ReadMarkers[unreadKey] AND persist
	//    the real notice_key ("turn:unread-42") + max(st.Cursor=200, notice.Cursor=245) = 245.
	app.SelectSession("ag-ios", "sess-unread")

	var localMarker api.SessionReadMarker
	var stillUnread bool
	st.Read(func(s *state.State) {
		localMarker = s.ReadMarkers[unreadKey]
		stillUnread = s.UnreadSessions[unreadKey]
	})
	if stillUnread {
		t.Fatalf("expected %q cleared from UnreadSessions after SelectSession", unreadKey)
	}
	if localMarker.NoticeKey != "turn:unread-42" || localMarker.Cursor != 245 {
		t.Fatalf("local ReadMarkers[%q] = %+v, want {NoticeKey:turn:unread-42 Cursor:245}", unreadKey, localMarker)
	}

	deadline := time.Now().Add(3 * time.Second)
	var persisted api.SessionReadMarker
	var found bool
	for time.Now().Before(deadline) {
		mu.Lock()
		persisted, found = serverMarkers[unreadKey]
		mu.Unlock()
		if found {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !found {
		t.Fatalf("expected POST /api/v1/sessions/read-markers for %q", unreadKey)
	}
	if persisted.NoticeKey != "turn:unread-42" || persisted.Cursor != 245 {
		t.Fatalf("persisted ReadMarker = %+v, want {NoticeKey:turn:unread-42 Cursor:245}", persisted)
	}

	// 2. Switch back to activeSess, then replay ApplyBootstrap with the server's persisted read markers
	//    and the original notifications: unreadSess MUST NOT resurrect!
	app.SelectSession("ag-ios", "sess-active")

	mu.Lock()
	rawMarkers := make(map[string]json.RawMessage, len(serverMarkers))
	for k, v := range serverMarkers {
		b, _ := json.Marshal(v)
		rawMarkers[k] = b
	}
	mu.Unlock()

	repeatBoot := boot
	repeatBoot.Cursor = 245
	repeatBoot.RawSessionReadMarkers = rawMarkers
	st.ApplyBootstrap(repeatBoot)

	var resurrected bool
	st.Read(func(s *state.State) {
		resurrected = s.UnreadSessions[unreadKey]
	})
	if resurrected {
		t.Fatalf("expected repeat ApplyBootstrap NOT to resurrect cleared unread %q", unreadKey)
	}

	// 3. Selecting fallbackSess (unread without LatestNotifications, st.Cursor=245) falls back to NoticeKey=key, Cursor=245.
	app.SelectSession("ag-ios", "sess-fallback")
	st.Read(func(s *state.State) {
		localMarker = s.ReadMarkers[fallbackKey]
	})
	if localMarker.NoticeKey != fallbackKey || localMarker.Cursor != 245 {
		t.Fatalf("fallback local ReadMarkers[%q] = %+v, want {NoticeKey:%s Cursor:245}", fallbackKey, localMarker, fallbackKey)
	}

	deadline = time.Now().Add(3 * time.Second)
	found = false
	for time.Now().Before(deadline) {
		mu.Lock()
		persisted, found = serverMarkers[fallbackKey]
		mu.Unlock()
		if found {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !found || persisted.NoticeKey != fallbackKey || persisted.Cursor != 245 {
		t.Fatalf("fallback persisted ReadMarker = %+v (found=%v), want {NoticeKey:%s Cursor:245}", persisted, found, fallbackKey)
	}

	// 4. When st.Cursor (500) > notice.Cursor (260), max(st.Cursor, notice.Cursor) = 500 is persisted.
	higherSess := api.Session{ID: "sess-higher-cursor", AgentID: "ag-ios", Title: "高游标会话", Status: "idle"}
	higherKey := higherSess.Key()
	st.Update(func(s *state.State) {
		s.Cursor = 500
		s.Sessions[higherKey] = higherSess
		s.UnreadSessions[higherKey] = true
		s.LatestNotifications[higherKey] = api.EventNotification{
			Cursor:    260,
			Key:       "turn:higher-1",
			Kind:      "task_completed",
			AgentID:   "ag-ios",
			SessionID: "sess-higher-cursor",
		}
	})
	app.SelectSession("ag-ios", "sess-higher-cursor")
	st.Read(func(s *state.State) {
		localMarker = s.ReadMarkers[higherKey]
	})
	if localMarker.NoticeKey != "turn:higher-1" || localMarker.Cursor != 500 {
		t.Fatalf("higher-cursor local ReadMarkers[%q] = %+v, want {NoticeKey:turn:higher-1 Cursor:500}", higherKey, localMarker)
	}
	deadline = time.Now().Add(3 * time.Second)
	found = false
	for time.Now().Before(deadline) {
		mu.Lock()
		persisted, found = serverMarkers[higherKey]
		mu.Unlock()
		if found {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !found || persisted.NoticeKey != "turn:higher-1" || persisted.Cursor != 500 {
		t.Fatalf("higher-cursor persisted ReadMarker = %+v (found=%v), want {NoticeKey:turn:higher-1 Cursor:500}", persisted, found)
	}
}
