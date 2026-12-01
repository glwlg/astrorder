package bots

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestDeliverablesRouteMatching(t *testing.T) {
	cases := []struct {
		method string
		path   string
		want   bool
	}{
		{http.MethodPost, BasePath + "/bot_1/inbox/upload", true},
		{http.MethodGet, BasePath + "/bot_1/inbox/upload", false},
		{http.MethodGet, BasePath + "/bot_1/inbox", true},
		{http.MethodPost, BasePath + "/bot_1/inbox", false},
		{http.MethodGet, BasePath + "/bot_1/jobs/job-123/deliverables", true},
		{http.MethodPost, BasePath + "/bot_1/jobs/job-123/deliverables", false},
		{http.MethodGet, BasePath + "/bot_1/jobs/job-123/other", false},
		// Existing routes must stay intact
		{http.MethodPost, BasePath + "/bot_1/upload", true},
		{http.MethodGet, BasePath + "/bot_1/shares", true},
		{http.MethodPost, BasePath + "/bot_1/shares", true},
		{http.MethodDelete, BasePath + "/bot_1/shares/share-1", true},
	}
	for _, tc := range cases {
		if got := Matches(tc.method, tc.path); got != tc.want {
			t.Errorf("Matches(%q, %q) = %v, want %v", tc.method, tc.path, got, tc.want)
		}
	}
}

func TestSanitizeInboxFilenameAndPathTraversalRejection(t *testing.T) {
	rejected := []string{
		"",
		"   ",
		".",
		"..",
		"../etc/passwd",
		"../../etc/passwd",
		`..\..\windows\system32\cmd.exe`,
		"foo/../../../bar.zip",
		"foo\\..\\bar.zip",
		"bad\x00name.zip",
		"bad\nname.txt",
		"...",
		"folder/",
	}
	for _, raw := range rejected {
		if got, err := SanitizeInboxFilename(raw); err == nil {
			t.Errorf("SanitizeInboxFilename(%q) succeeded with %q, want error", raw, got)
		}
	}

	sanitizedCases := []struct {
		raw  string
		want string
	}{
		{"four-way-mobile-ai-video-v2.zip", "four-way-mobile-ai-video-v2.zip"},
		{"素材包_v2.zip", "素材包_v2.zip"},
		{`C:\fakepath\four-way-mobile-ai-video-v2.zip`, "four-way-mobile-ai-video-v2.zip"},
		{"nested/dir/poster.jpg", "poster.jpg"},
		{"clip:01*final?.mp4", "clip_01_final_.mp4"},
		{".hidden-notes.md", "hidden-notes.md"},
	}
	for _, tc := range sanitizedCases {
		got, err := SanitizeInboxFilename(tc.raw)
		if err != nil {
			t.Errorf("SanitizeInboxFilename(%q) unexpected error: %v", tc.raw, err)
			continue
		}
		if got != tc.want {
			t.Errorf("SanitizeInboxFilename(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	badSegments := []string{"", ".", "..", ".hidden", "../evil", `..\evil`, "a/b", `a\b`, "c:evil", "a\x00b"}
	for _, seg := range badSegments {
		if got, err := ValidateSafeSegment(seg); err == nil {
			t.Errorf("ValidateSafeSegment(%q) = %q, want error", seg, got)
		}
	}
	if got, err := ValidateSafeSegment("job-20261130-120000-ab12"); err != nil || got != "job-20261130-120000-ab12" {
		t.Fatalf("ValidateSafeSegment valid job id failed: got=%q err=%v", got, err)
	}
}

func TestClassifyDeliverableKindAndRawURL(t *testing.T) {
	cases := []struct {
		name            string
		wantDeliverable string
		wantInbox       string
	}{
		{"promo-2k.mp4", DeliverableKindVideo, DeliverableKindVideo},
		{"clip.MOV", DeliverableKindVideo, DeliverableKindVideo},
		{"demo.webm", DeliverableKindVideo, DeliverableKindVideo},
		{"poster.jpg", DeliverableKindImage, DeliverableKindImage},
		{"thumb.JPEG", DeliverableKindImage, DeliverableKindImage},
		{"cover.png", DeliverableKindImage, DeliverableKindImage},
		{"banner.webp", DeliverableKindImage, DeliverableKindImage},
		{"captions.srt", DeliverableKindSubtitle, DeliverableKindSubtitle},
		{"track.vtt", DeliverableKindSubtitle, DeliverableKindSubtitle},
		{"TREATMENT.md", DeliverableKindDocument, DeliverableKindDocument},
		{"CREDITS.txt", DeliverableKindDocument, DeliverableKindDocument},
		{"deck.pdf", DeliverableKindDocument, DeliverableKindDocument},
		{"manifest.json", DeliverableKindDocument, DeliverableKindDocument},
		{"four-way-mobile-ai-video-v2.zip", DeliverableKindOther, DeliverableKindArchive},
		{"raw.bin", DeliverableKindOther, DeliverableKindOther},
	}
	for _, tc := range cases {
		if got := ClassifyDeliverableKind(tc.name); got != tc.wantDeliverable {
			t.Errorf("ClassifyDeliverableKind(%q) = %q, want %q", tc.name, got, tc.wantDeliverable)
		}
		if got := ClassifyInboxKind(tc.name); got != tc.wantInbox {
			t.Errorf("ClassifyInboxKind(%q) = %q, want %q", tc.name, got, tc.wantInbox)
		}
	}

	localRaw := buildFilesRawURL("/tmp/ws/output/job-1/final.mp4", "", "")
	parsedLocal, err := url.Parse(localRaw)
	if err != nil {
		t.Fatalf("parse local raw_url: %v", err)
	}
	if parsedLocal.Path != "/api/v1/files/raw" || parsedLocal.Query().Get("path") != "/tmp/ws/output/job-1/final.mp4" || parsedLocal.Query().Get("connection_id") != "" {
		t.Fatalf("unexpected local raw_url: %q", localRaw)
	}

	remoteRaw := buildFilesRawURL("/home/user/video/output/job-1/final.mp4", "ssh-remote-42", "sess-99")
	parsedRemote, err := url.Parse(remoteRaw)
	if err != nil {
		t.Fatalf("parse remote raw_url: %v", err)
	}
	if parsedRemote.Path != "/api/v1/files/raw" ||
		parsedRemote.Query().Get("path") != "/home/user/video/output/job-1/final.mp4" ||
		parsedRemote.Query().Get("connection_id") != "ssh-remote-42" ||
		parsedRemote.Query().Get("session_id") != "sess-99" {
		t.Fatalf("unexpected remote raw_url: %q", remoteRaw)
	}
}

func makeMultipartUploadRequest(t *testing.T, targetURL, fieldName, filename string, content []byte, extraFields map[string]string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range extraFields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	part, err := mw.CreateFormFile(fieldName, filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, targetURL, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

func TestInboxDropUploadListAndTraversalHTTP(t *testing.T) {
	svc, _, tmp := setupTestService(t, nil, nil)
	ctx := context.Background()
	botWS := filepath.Join(tmp, "video-studio")

	bot, err := svc.registry.Create(ctx, CreateBotRequest{
		Name:           "视频制作师",
		Slug:           "video-studio",
		Workspace:      botWS,
		DefaultAgentID: "antigravity",
	})
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}

	// 1. Empty inbox initially returns 200 with empty slices.
	listEmptyReq := httptest.NewRequest(http.MethodGet, BasePath+"/"+bot.ID+"/inbox", nil)
	listEmptyW := httptest.NewRecorder()
	svc.ServeHTTP(listEmptyW, listEmptyReq)
	if listEmptyW.Code != http.StatusOK {
		t.Fatalf("empty inbox list status = %d, body = %s", listEmptyW.Code, listEmptyW.Body.String())
	}
	var emptyResp BotInboxListResponse
	if err := json.Unmarshal(listEmptyW.Body.Bytes(), &emptyResp); err != nil {
		t.Fatal(err)
	}
	if len(emptyResp.Batches) != 0 || len(emptyResp.Items) != 0 {
		t.Fatalf("expected empty inbox, got %+v", emptyResp)
	}

	// 2. Reject path traversal in filename and batch_id via HTTP 400.
	evilReq := makeMultipartUploadRequest(t, BasePath+"/"+bot.ID+"/inbox/upload", "file", "../../etc/passwd", []byte("evil"), nil)
	evilW := httptest.NewRecorder()
	svc.ServeHTTP(evilW, evilReq)
	if evilW.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for traversal filename, got %d body=%s", evilW.Code, evilW.Body.String())
	}

	evilWinReq := makeMultipartUploadRequest(t, BasePath+"/"+bot.ID+"/inbox/upload", "file", `..\..\evil.bat`, []byte("evil"), nil)
	evilWinW := httptest.NewRecorder()
	svc.ServeHTTP(evilWinW, evilWinReq)
	if evilWinW.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for backslash traversal filename, got %d body=%s", evilWinW.Code, evilWinW.Body.String())
	}

	evilBatchReq := makeMultipartUploadRequest(t, BasePath+"/"+bot.ID+"/inbox/upload", "file", "ok.zip", []byte("zip"), map[string]string{"batch_id": "../escape"})
	evilBatchW := httptest.NewRecorder()
	svc.ServeHTTP(evilBatchW, evilBatchReq)
	if evilBatchW.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for traversal batch_id, got %d body=%s", evilBatchW.Code, evilBatchW.Body.String())
	}

	// Reject empty (0-byte) uploads BEFORE creating any batch directory in inbox/.
	emptyReq := makeMultipartUploadRequest(t, BasePath+"/"+bot.ID+"/inbox/upload", "file", "empty.zip", nil, nil)
	emptyW := httptest.NewRecorder()
	svc.ServeHTTP(emptyW, emptyReq)
	if emptyW.Code != http.StatusBadRequest || !strings.Contains(emptyW.Body.String(), "内容为空") {
		t.Fatalf("expected 400 empty-file rejection, got %d body=%s", emptyW.Code, emptyW.Body.String())
	}
	if _, statErr := os.Stat(filepath.Join(botWS, "inbox")); statErr == nil {
		t.Fatalf("empty upload should not create inbox/ directory")
	}

	// 3. Upload a .zip material bundle via POST /api/v1/bots/{id}/inbox/upload.
	zipPayload := []byte("PK\x03\x04four-way-mobile-ai-video-v2-archive-bytes")
	upReq := makeMultipartUploadRequest(t, BasePath+"/"+bot.ID+"/inbox/upload", "file", "four-way-mobile-ai-video-v2.zip", zipPayload, nil)
	upW := httptest.NewRecorder()
	svc.ServeHTTP(upW, upReq)
	if upW.Code != http.StatusOK {
		t.Fatalf("inbox upload status = %d, body = %s", upW.Code, upW.Body.String())
	}
	var upResp InboxUploadResponse
	if err := json.Unmarshal(upW.Body.Bytes(), &upResp); err != nil {
		t.Fatal(err)
	}
	if !upResp.OK || upResp.BatchID == "" || upResp.Name != "four-way-mobile-ai-video-v2.zip" || upResp.Kind != DeliverableKindArchive || upResp.Size != int64(len(zipPayload)) {
		t.Fatalf("unexpected upload response: %+v", upResp)
	}
	wantRel := "inbox/" + upResp.BatchID + "/four-way-mobile-ai-video-v2.zip"
	if upResp.RelativePath != wantRel {
		t.Fatalf("relative_path = %q, want %q", upResp.RelativePath, wantRel)
	}
	diskBytes, err := os.ReadFile(upResp.AbsPath)
	if err != nil || !bytes.Equal(diskBytes, zipPayload) {
		t.Fatalf("uploaded file mismatch on disk: err=%v bytes=%q", err, string(diskBytes))
	}

	// 4. Also drop a manual file directly into <botWS>/inbox/ to confirm direct inbox files are listed.
	manualPath := filepath.Join(botWS, "inbox", "manual-notes.md")
	if err := os.WriteFile(manualPath, []byte("# notes"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 5. Concurrent uploads under -race detector.
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			name := "clip-" + string(rune('a'+idx)) + ".mp4"
			req := makeMultipartUploadRequest(t, BasePath+"/"+bot.ID+"/inbox/upload", "file", name, []byte("mp4-payload"), nil)
			w := httptest.NewRecorder()
			svc.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Errorf("concurrent upload %s status=%d body=%s", name, w.Code, w.Body.String())
			}
		}(i)
	}
	wg.Wait()

	// 6. List inbox batches and confirm both uploaded batches and direct manual file appear.
	listReq := httptest.NewRequest(http.MethodGet, BasePath+"/"+bot.ID+"/inbox", nil)
	listW := httptest.NewRecorder()
	svc.ServeHTTP(listW, listReq)
	if listW.Code != http.StatusOK {
		t.Fatalf("inbox list status = %d, body = %s", listW.Code, listW.Body.String())
	}
	var listResp BotInboxListResponse
	if err := json.Unmarshal(listW.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Items) < 6 {
		t.Fatalf("expected at least 6 inbox items (1 zip + 1 manual + 4 concurrent), got %d: %+v", len(listResp.Items), listResp.Items)
	}
	foundZip := false
	foundManual := false
	for _, it := range listResp.Items {
		if it.RelativePath == wantRel && it.Kind == DeliverableKindArchive {
			foundZip = true
		}
		if it.RelativePath == "inbox/manual-notes.md" && it.Kind == DeliverableKindDocument {
			foundManual = true
		}
	}
	if !foundZip || !foundManual {
		t.Fatalf("expected both uploaded zip and manual file in inbox list, foundZip=%v foundManual=%v items=%+v", foundZip, foundManual, listResp.Items)
	}
}

func TestJobDeliverablesScanningClassificationAndHistoryFallback(t *testing.T) {
	var historyMsgs []map[string]any
	history := func(_ context.Context, _, _ string, _ int) ([]map[string]any, error) {
		return historyMsgs, nil
	}

	svc, _, tmp := setupTestService(t, nil, history)
	ctx := context.Background()
	botWS := filepath.Join(tmp, "video-studio")

	bot, err := svc.registry.Create(ctx, CreateBotRequest{
		Name:           "视频制作师",
		Slug:           "video-studio",
		Workspace:      botWS,
		DefaultAgentID: "antigravity",
	})
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}

	// 1. Reject path traversal jobId.
	badJobReq := httptest.NewRequest(http.MethodGet, BasePath+"/"+bot.ID+"/jobs/..%5Csecret/deliverables", nil)
	badJobW := httptest.NewRecorder()
	svc.ServeHTTP(badJobW, badJobReq)
	if badJobW.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for traversal jobId, got %d body=%s", badJobW.Code, badJobW.Body.String())
	}

	// 2. Populate <botWS>/output/job-20261130-120000-ab12/ with all 5 deliverable kinds.
	jobID := "job-20261130-120000-ab12"
	outDir := filepath.Join(botWS, "output", jobID)
	if err := os.MkdirAll(filepath.Join(outDir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	seedFiles := map[string]string{
		"final-2k.mp4":        "fake-mp4-video-stream",
		"poster.jpg":          "fake-jpeg-poster",
		"captions.srt":        "1\n00:00:00,000 --> 00:00:02,000\nHello\n",
		"TREATMENT.md":        "# Treatment\nScene 1",
		"CREDITS.txt":         "Directed by Astrorder Bot",
		"docs/manifest.json":  `{"fps":60}`,
		"project-archive.bin": "binary-blob",
		".hidden-ignore.tmp":  "should be skipped",
	}
	for rel, body := range seedFiles {
		full := filepath.Join(outDir, filepath.FromSlash(rel))
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	req := httptest.NewRequest(http.MethodGet, BasePath+"/"+bot.ID+"/jobs/"+jobID+"/deliverables?session_id=sess-video-1", nil)
	w := httptest.NewRecorder()
	svc.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("deliverables status = %d, body = %s", w.Code, w.Body.String())
	}
	var resp JobDeliverablesResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.JobID != jobID || resp.OutputDir != outDir {
		t.Fatalf("unexpected header: job_id=%q output_dir=%q want=%q", resp.JobID, resp.OutputDir, outDir)
	}
	if len(resp.Items) != 7 {
		t.Fatalf("expected 7 non-hidden deliverables, got %d: %+v", len(resp.Items), resp.Items)
	}
	// Verify gallery priority sorting: video -> image -> subtitle -> document -> other
	if resp.Items[0].Kind != DeliverableKindVideo || resp.Items[0].Name != "final-2k.mp4" {
		t.Fatalf("expected video first, got %+v", resp.Items[0])
	}
	if resp.Items[1].Kind != DeliverableKindImage || resp.Items[1].Name != "poster.jpg" {
		t.Fatalf("expected image second, got %+v", resp.Items[1])
	}
	if resp.Items[2].Kind != DeliverableKindSubtitle || resp.Items[2].Name != "captions.srt" {
		t.Fatalf("expected subtitle third, got %+v", resp.Items[2])
	}
	if resp.Items[len(resp.Items)-1].Kind != DeliverableKindOther || resp.Items[len(resp.Items)-1].Name != "project-archive.bin" {
		t.Fatalf("expected other last, got %+v", resp.Items[len(resp.Items)-1])
	}
	// Verify raw_url points to /api/v1/files/raw with exact abs path and session_id
	parsedRaw, err := url.Parse(resp.Items[0].RawURL)
	if err != nil {
		t.Fatalf("parse raw_url: %v", err)
	}
	if parsedRaw.Path != "/api/v1/files/raw" ||
		parsedRaw.Query().Get("path") != filepath.Join(outDir, "final-2k.mp4") ||
		parsedRaw.Query().Get("session_id") != "sess-video-1" {
		t.Fatalf("unexpected raw_url: %q", resp.Items[0].RawURL)
	}

	// 3. Query by session ID when output/<sessionId>/ does not exist, resolving job ID from history!
	historyMsgs = []map[string]any{
		{"role": "user", "text": "【Bot 任务派单 · 视频制作师 | " + jobID + "】\n\n制作宣传片"},
		{"role": "assistant", "text": "已完成渲染。"},
	}
	sessReq := httptest.NewRequest(http.MethodGet, BasePath+"/"+bot.ID+"/jobs/sess-video-1/deliverables?session_id=sess-video-1", nil)
	sessW := httptest.NewRecorder()
	svc.ServeHTTP(sessW, sessReq)
	if sessW.Code != http.StatusOK {
		t.Fatalf("session fallback deliverables status = %d, body = %s", sessW.Code, sessW.Body.String())
	}
	var sessResp JobDeliverablesResponse
	if err := json.Unmarshal(sessW.Body.Bytes(), &sessResp); err != nil {
		t.Fatal(err)
	}
	if len(sessResp.Items) != 7 || sessResp.OutputDir != outDir {
		t.Fatalf("expected history job_id fallback to discover 7 items in %q, got %d in %q", outDir, len(sessResp.Items), sessResp.OutputDir)
	}

	// 4. Fallback when Bot wrote files to custom output/<project>/ and mentioned paths in Markdown reply.
	customDir := filepath.Join(botWS, "output", "four-way-promo")
	if err := os.MkdirAll(customDir, 0o755); err != nil {
		t.Fatal(err)
	}
	customMP4 := filepath.Join(customDir, "four-way.mp4")
	customPoster := filepath.Join(customDir, "poster.jpg")
	if err := os.WriteFile(customMP4, []byte("mp4"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(customPoster, []byte("jpg"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Also create a file outside botWS, hidden dotfiles/dotdirs, and inside inbox/ to verify they are NOT leaked.
	outsideFile := filepath.Join(tmp, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	envFile := filepath.Join(botWS, ".env")
	if err := os.WriteFile(envFile, []byte("API_KEY=super-secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitDir := filepath.Join(botWS, ".git")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitBak := filepath.Join(gitDir, "config.bak")
	if err := os.WriteFile(gitBak, []byte("[core]"), 0o644); err != nil {
		t.Fatal(err)
	}
	hiddenOutputFile := filepath.Join(customDir, ".secret.txt")
	if err := os.WriteFile(hiddenOutputFile, []byte("hidden-secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	historyMsgs = []map[string]any{
		{"role": "assistant", "text": "已交付成片 `output/four-way-promo/four-way.mp4` 与封面 `" + customPoster + "`，忽略 `" + outsideFile + "`、`" + envFile + "`、`" + gitBak + "`、`" + hiddenOutputFile + "`、`output/four-way-promo/.secret.txt` 和 `inbox/raw.zip`。"},
	}
	mdReq := httptest.NewRequest(http.MethodGet, BasePath+"/"+bot.ID+"/jobs/sess-markdown-only/deliverables?session_id=sess-markdown-only", nil)
	mdW := httptest.NewRecorder()
	svc.ServeHTTP(mdW, mdReq)
	if mdW.Code != http.StatusOK {
		t.Fatalf("markdown fallback status = %d, body = %s", mdW.Code, mdW.Body.String())
	}
	var mdResp JobDeliverablesResponse
	if err := json.Unmarshal(mdW.Body.Bytes(), &mdResp); err != nil {
		t.Fatal(err)
	}
	if len(mdResp.Items) != 2 {
		t.Fatalf("expected exactly 2 safe deliverables from markdown fallback, got %+v", mdResp.Items)
	}
	for _, it := range mdResp.Items {
		if strings.Contains(it.Path, "secret.txt") ||
			strings.Contains(it.RelativePath, "inbox/") ||
			strings.Contains(it.RelativePath, ".env") ||
			strings.Contains(it.RelativePath, ".git") ||
			strings.HasPrefix(it.Name, ".") {
			t.Fatalf("leaked non-deliverable or hidden path: %+v", it)
		}
	}

	// Direct unit check on resolveWorkspaceDeliverableCandidate dot-segment rejection.
	wsNorm := strings.ReplaceAll(botWS, "\\", "/")
	hiddenCandidates := []string{
		envFile,
		gitBak,
		hiddenOutputFile,
		"output/.hidden/video.mp4",
		"output/four-way-promo/.secret.txt",
	}
	for _, cand := range hiddenCandidates {
		if rel, abs, ok := resolveWorkspaceDeliverableCandidate("", botWS, wsNorm, cand); ok {
			t.Fatalf("expected hidden candidate %q to be rejected, got rel=%q abs=%q", cand, rel, abs)
		}
	}

	// 5. Missing job output without session_id returns 200 with empty items.
	missReq := httptest.NewRequest(http.MethodGet, BasePath+"/"+bot.ID+"/jobs/job-missing/deliverables", nil)
	missW := httptest.NewRecorder()
	svc.ServeHTTP(missW, missReq)
	if missW.Code != http.StatusOK {
		t.Fatalf("missing job status = %d, body = %s", missW.Code, missW.Body.String())
	}
	var missResp JobDeliverablesResponse
	if err := json.Unmarshal(missW.Body.Bytes(), &missResp); err != nil {
		t.Fatal(err)
	}
	if len(missResp.Items) != 0 {
		t.Fatalf("expected empty items for missing job, got %+v", missResp.Items)
	}
}
