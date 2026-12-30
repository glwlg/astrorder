package sessions

import (
	"astrorder.dev/app-server/internal/targetfs"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRegisteredAttachmentsUseBytesAndScopedTargetFiles(t *testing.T) {
	h, st, _, cleanup := setupTestServer(t, &mockDaemonServer{})
	defer cleanup()
	ctx := context.Background()
	h.attachmentsDir = t.TempDir()
	work := t.TempDir()
	h.resolver = targetfs.NewResolver(targetfs.ResolverOptions{Store: st, DefaultWorkspace: work, AllowedRoots: []string{work}})
	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "a", "kind": "codex", "name": "fixture", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.attachmentsDir, "record.blob"), []byte("file bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddAttachment(ctx, map[string]any{"id": "att", "name": "note.txt", "media_type": "text/plain", "storage_name": "record.blob", "size": 10}); err != nil {
		t.Fatal(err)
	}
	cmd := map[string]any{"id": "command", "agent_id": "a", "text": "request", "attachments": []any{map[string]any{"id": "att"}}}
	session := map[string]any{"workspace": work}
	parts, err := h.commandInputs(ctx, cmd, session)
	if err != nil {
		t.Fatal(err)
	}
	text := parts[0].GetText().Text
	if !strings.Contains(text, ".astrorder/attachments/") || strings.Contains(text, h.attachmentsDir) {
		t.Fatalf("attachment input target=%s", text)
	}
	matches, err := filepath.Glob(filepath.Join(work, ".astrorder", "attachments", "*", "note.txt"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("staged files=%v %v", matches, err)
	}
	data, err := os.ReadFile(matches[0])
	if err != nil || string(data) != "file bytes" {
		t.Fatal("staged attachment mismatch")
	}
	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "a", "kind": "hermes", "name": "fixture", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	parts, err = h.commandInputs(ctx, cmd, session)
	if err != nil || len(parts) != 2 || string(parts[1].GetAttachment().Content) != "file bytes" {
		t.Fatalf("path-free Hermes bytes=%+v %v", parts, err)
	}
	h.maxAttachmentSize = 3
	if _, err = h.commandInputs(ctx, cmd, session); err == nil {
		t.Fatal("oversize attachment accepted")
	}
}
func TestQueuedSendUsesClaimedPayloadAndDoesNotDispatchTwice(t *testing.T) {
	commandSendCalls = 0
	h, st, _, cleanup := setupTestServer(t, &mockDaemonServer{})
	defer cleanup()
	ctx := context.Background()
	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "a", "kind": "codex", "name": "fixture", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{"id": "s", "agent_id": "a", "title": "fixture", "status": "idle", "updated_at": "2026-10-09T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Submit(ctx, map[string]any{"id": "queued", "agent_id": "a", "session_id": "s", "action": "enqueue", "text": "stored text"}); err != nil {
		t.Fatal(err)
	}
	for i, expected := range []int{200, 409} {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/commands/queued/send", strings.NewReader(`{"agent_id":"a","session_id":"s"}`))
		r.Header.Set("Authorization", "Bearer browser-sec")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != expected {
			t.Fatalf("send %d=%d %s", i, w.Code, w.Body.String())
		}
	}
	if commandSendCalls != 1 {
		t.Fatalf("dispatch count=%d", commandSendCalls)
	}
}


func TestGrokAttachmentValidationAndDelivery(t *testing.T) {
	h, st, _, cleanup := setupTestServer(t, &mockDaemonServer{})
	defer cleanup()
	ctx := context.Background()
	h.attachmentsDir = t.TempDir()
	work := t.TempDir()

	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "grok-agent", "kind": "grok", "name": "Grok Agent", "status": "ready"}); err != nil {
		t.Fatal(err)
	}

	// 1. Text attachment should succeed and deliver content bytes
	if err := os.WriteFile(filepath.Join(h.attachmentsDir, "text.blob"), []byte("hello grok text"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddAttachment(ctx, map[string]any{"id": "att-text", "name": "test.txt", "media_type": "text/plain", "storage_name": "text.blob", "size": 15}); err != nil {
		t.Fatal(err)
	}
	cmdText := map[string]any{"id": "cmd-text", "agent_id": "grok-agent", "text": "review this", "attachments": []any{map[string]any{"id": "att-text"}}}
	parts, err := h.commandInputs(ctx, cmdText, map[string]any{"workspace": work})
	if err != nil {
		t.Fatalf("text attachment should succeed, got: %v", err)
	}
	if len(parts) != 2 || parts[1].GetAttachment() == nil {
		t.Fatalf("expected 2 parts with attachment, got: %+v", parts)
	}
	att := parts[1].GetAttachment()
	if att.Name != "test.txt" || string(att.Content) != "hello grok text" {
		t.Fatalf("attachment content mismatch: %+v", att)
	}

	// 2. Image attachment should be explicitly rejected (image=false)
	if err := os.WriteFile(filepath.Join(h.attachmentsDir, "image.blob"), []byte("fake png bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddAttachment(ctx, map[string]any{"id": "att-img", "name": "pic.png", "media_type": "image/png", "storage_name": "image.blob", "size": 14}); err != nil {
		t.Fatal(err)
	}
	cmdImg := map[string]any{"id": "cmd-img", "agent_id": "grok-agent", "text": "look at image", "attachments": []any{map[string]any{"id": "att-img"}}}
	if _, err := h.commandInputs(ctx, cmdImg, map[string]any{"workspace": work}); err == nil {
		t.Fatal("expected error rejecting image attachment for grok, got nil")
	}

	// 3. Binary attachment should be explicitly rejected
	if err := os.WriteFile(filepath.Join(h.attachmentsDir, "bin.blob"), []byte{0xff, 0xfe, 0x00, 0x01, 0x80}, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddAttachment(ctx, map[string]any{"id": "att-bin", "name": "data.bin", "media_type": "application/octet-stream", "storage_name": "bin.blob", "size": 5}); err != nil {
		t.Fatal(err)
	}
	cmdBin := map[string]any{"id": "cmd-bin", "agent_id": "grok-agent", "text": "run binary", "attachments": []any{map[string]any{"id": "att-bin"}}}
	if _, err := h.commandInputs(ctx, cmdBin, map[string]any{"workspace": work}); err == nil {
		t.Fatal("expected error rejecting binary attachment for grok, got nil")
	}
}

func TestAntigravityStagesImageAndFileAttachmentsToTargetWorkspace(t *testing.T) {
	h, st, _, cleanup := setupTestServer(t, &mockDaemonServer{})
	defer cleanup()
	ctx := context.Background()
	h.attachmentsDir = t.TempDir()
	work := t.TempDir()
	h.resolver = targetfs.NewResolver(targetfs.ResolverOptions{Store: st, DefaultWorkspace: work, AllowedRoots: []string{work}})

	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "agy-agent", "kind": "antigravity", "name": "Antigravity", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.attachmentsDir, "shot.blob"), []byte("png-payload"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.attachmentsDir, "spec.blob"), []byte("spec-payload"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddAttachment(ctx, map[string]any{"id": "att-shot", "name": "shot.png", "media_type": "image/png", "storage_name": "shot.blob", "size": 11}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddAttachment(ctx, map[string]any{"id": "att-spec", "name": "spec.md", "media_type": "text/markdown", "storage_name": "spec.blob", "size": 12}); err != nil {
		t.Fatal(err)
	}

	cmd := map[string]any{
		"id":          "cmd-agy",
		"agent_id":    "agy-agent",
		"text":        "inspect screenshot and spec",
		"attachments": []any{map[string]any{"id": "att-shot"}, map[string]any{"id": "att-spec"}},
	}
	parts, err := h.commandInputs(ctx, cmd, map[string]any{"workspace": work})
	if err != nil {
		t.Fatalf("antigravity attachment preparation failed: %v", err)
	}
	if len(parts) != 2 || parts[0].GetText() == nil || parts[1].GetImageUrl() == nil {
		t.Fatalf("antigravity ACP must send text + native base64 ImageUrl InputPart, got: %+v", parts)
	}
	if !strings.HasPrefix(parts[1].GetImageUrl().GetUrl(), "data:image/png;base64,") {
		t.Fatalf("expected base64 PNG data URI, got %q", parts[1].GetImageUrl().GetUrl())
	}
	text := parts[0].GetText().Text
	if !strings.Contains(text, "spec.md") || !strings.Contains(text, ".astrorder/attachments/") {
		t.Fatalf("staged non-image file path missing from prompt text: %q", text)
	}
	matches, err := filepath.Glob(filepath.Join(work, ".astrorder", "attachments", "*", "spec.md"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("expected staged file spec.md, got %v (err=%v)", matches, err)
	}
}

func TestCommandInputsSniffsMisnamedImageMagicBytes(t *testing.T) {
	h, st, _, cleanup := setupTestServer(t, &mockDaemonServer{})
	defer cleanup()
	ctx := context.Background()
	h.attachmentsDir = t.TempDir()
	work := t.TempDir()
	h.resolver = targetfs.NewResolver(targetfs.ResolverOptions{Store: st, DefaultWorkspace: work, AllowedRoots: []string{work}})

	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "agy-agent", "kind": "antigravity", "name": "Antigravity", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "hermes-agent", "kind": "hermes", "name": "Hermes", "status": "ready"}); err != nil {
		t.Fatal(err)
	}

	// PNG payload misnamed as .jpg with stored media_type=image/jpeg (common in WeChat shares)
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R'}
	if err := os.WriteFile(filepath.Join(h.attachmentsDir, "wechat.blob"), pngBytes, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddAttachment(ctx, map[string]any{"id": "att-wechat", "name": "wechat.jpg", "media_type": "image/jpeg", "storage_name": "wechat.blob", "size": len(pngBytes)}); err != nil {
		t.Fatal(err)
	}

	// BMP payload misnamed as .jpg with stored media_type=image/jpeg (unsupported as inline ACP image)
	bmpBytes := []byte{'B', 'M', 0x36, 0, 0, 0, 0, 0, 0, 0, 0x36, 0, 0, 0, 40, 0, 0, 0}
	if err := os.WriteFile(filepath.Join(h.attachmentsDir, "legacy.blob"), bmpBytes, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddAttachment(ctx, map[string]any{"id": "att-bmp", "name": "legacy.jpg", "media_type": "image/jpeg", "storage_name": "legacy.blob", "size": len(bmpBytes)}); err != nil {
		t.Fatal(err)
	}

	// Antigravity: PNG-in-JPG must emit data:image/png;base64,... and BMP-in-JPG must stage as a file instead of emitting broken image/jpeg
	cmdAgy := map[string]any{
		"id":          "cmd-sniff-agy",
		"agent_id":    "agy-agent",
		"text":        "check misnamed images",
		"attachments": []any{map[string]any{"id": "att-wechat"}, map[string]any{"id": "att-bmp"}},
	}
	parts, err := h.commandInputs(ctx, cmdAgy, map[string]any{"workspace": work})
	if err != nil {
		t.Fatalf("commandInputs antigravity failed: %v", err)
	}
	if len(parts) != 2 || parts[0].GetText() == nil || parts[1].GetImageUrl() == nil {
		t.Fatalf("expected 1 text + 1 image part, got %+v", parts)
	}
	if !strings.HasPrefix(parts[1].GetImageUrl().GetUrl(), "data:image/png;base64,") {
		t.Fatalf("expected sniffed data:image/png;base64, URI, got %q", parts[1].GetImageUrl().GetUrl())
	}
	if !strings.Contains(parts[0].GetText().GetText(), "legacy.jpg") {
		t.Fatalf("expected misnamed BMP staged as file ref in prompt, got %q", parts[0].GetText().GetText())
	}

	// Hermes: PNG-in-JPG must receive corrected image/png media_type and aligned .png filename
	cmdHermes := map[string]any{
		"id":          "cmd-sniff-hermes",
		"agent_id":    "hermes-agent",
		"text":        "check hermes image",
		"attachments": []any{map[string]any{"id": "att-wechat"}},
	}
	hParts, err := h.commandInputs(ctx, cmdHermes, map[string]any{"workspace": work})
	if err != nil {
		t.Fatalf("commandInputs hermes failed: %v", err)
	}
	if len(hParts) != 2 || hParts[1].GetAttachment() == nil {
		t.Fatalf("expected text + attachment part for hermes, got %+v", hParts)
	}
	att := hParts[1].GetAttachment()
	if att.MediaType != "image/png" || att.Name != "wechat.png" {
		t.Fatalf("expected hermes attachment image/png + wechat.png, got media=%q name=%q", att.MediaType, att.Name)
	}
}

func TestLargeMultiPDFAndOversizedImageRelayToWorkspaceFiles(t *testing.T) {
	h, st, _, cleanup := setupTestServer(t, &mockDaemonServer{})
	defer cleanup()
	ctx := context.Background()
	h.attachmentsDir = t.TempDir()
	work := t.TempDir()
	h.maxAttachmentSize = 200 * 1024 * 1024
	h.resolver = targetfs.NewResolver(targetfs.ResolverOptions{Store: st, DefaultWorkspace: work, AllowedRoots: []string{work}})

	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "agy-agent", "kind": "antigravity", "name": "Antigravity", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "hermes-agent", "kind": "hermes", "name": "Hermes", "status": "ready"}); err != nil {
		t.Fatal(err)
	}

	// 1. Three PDFs totaling > 10 MiB (each 5 MiB -> 15 MiB total) must stage cleanly without hitting the old 10 MiB cap.
	pdfChunk := make([]byte, 5*1024*1024)
	copy(pdfChunk, "%PDF-1.7\n")
	for i, name := range []string{"doc-1.pdf", "doc-2.pdf", "doc-3.pdf"} {
		blobName := "pdf-" + string(rune('1'+i)) + ".blob"
		if err := os.WriteFile(filepath.Join(h.attachmentsDir, blobName), pdfChunk, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := st.AddAttachment(ctx, map[string]any{
			"id": "att-pdf-" + string(rune('1'+i)), "name": name, "media_type": "application/pdf", "storage_name": blobName, "size": len(pdfChunk),
		}); err != nil {
			t.Fatal(err)
		}
	}

	cmdPDFs := map[string]any{
		"id":          "cmd-multi-pdf",
		"agent_id":    "agy-agent",
		"text":        "review three interface docs",
		"attachments": []any{map[string]any{"id": "att-pdf-1"}, map[string]any{"id": "att-pdf-2"}, map[string]any{"id": "att-pdf-3"}},
	}
	parts, err := h.commandInputs(ctx, cmdPDFs, map[string]any{"workspace": work})
	if err != nil {
		t.Fatalf("multi large PDF staging failed: %v", err)
	}
	if len(parts) != 1 || parts[0].GetText() == nil {
		t.Fatalf("expected 1 expanded text part with file refs, got %+v", parts)
	}
	promptText := parts[0].GetText().GetText()
	for _, name := range []string{"doc-1.pdf", "doc-2.pdf", "doc-3.pdf"} {
		if !strings.Contains(promptText, name) {
			t.Fatalf("expected staged ref for %s in prompt: %q", name, promptText)
		}
		matches, globErr := filepath.Glob(filepath.Join(work, ".astrorder", "attachments", "*", name))
		if globErr != nil || len(matches) != 1 {
			t.Fatalf("expected staged file %s on disk, got %v (err=%v)", name, matches, globErr)
		}
	}

	// 2. Oversized image (> 4 MiB single inline cap) + duplicate filename must automatically relay to workspace files.
	bigPNG := make([]byte, 5*1024*1024)
	copy(bigPNG, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	smallPNG := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3, 4}
	if err := os.WriteFile(filepath.Join(h.attachmentsDir, "big-shot-1.blob"), bigPNG, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.attachmentsDir, "big-shot-2.blob"), bigPNG, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.attachmentsDir, "small-shot.blob"), smallPNG, 0600); err != nil {
		t.Fatal(err)
	}
	for _, rec := range []map[string]any{
		{"id": "att-big-1", "name": "shot.png", "media_type": "image/png", "storage_name": "big-shot-1.blob", "size": len(bigPNG)},
		{"id": "att-big-2", "name": "shot.png", "media_type": "image/png", "storage_name": "big-shot-2.blob", "size": len(bigPNG)},
		{"id": "att-small", "name": "mini.png", "media_type": "image/png", "storage_name": "small-shot.blob", "size": len(smallPNG)},
	} {
		if _, err := st.AddAttachment(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}

	cmdImages := map[string]any{
		"id":          "cmd-oversized-images",
		"agent_id":    "agy-agent",
		"text":        "check screenshots",
		"attachments": []any{map[string]any{"id": "att-small"}, map[string]any{"id": "att-big-1"}, map[string]any{"id": "att-big-2"}},
	}
	imgParts, err := h.commandInputs(ctx, cmdImages, map[string]any{"workspace": work})
	if err != nil {
		t.Fatalf("oversized image relay failed: %v", err)
	}
	if len(imgParts) != 2 || imgParts[0].GetText() == nil || imgParts[1].GetImageUrl() == nil {
		t.Fatalf("expected 1 text (with 2 relayed big images) + 1 inline small image, got %d parts", len(imgParts))
	}
	relayedText := imgParts[0].GetText().GetText()
	if !strings.Contains(relayedText, "/shot.png") || !strings.Contains(relayedText, "/shot-2.png") {
		t.Fatalf("expected deduplicated relayed filenames shot.png and shot-2.png, got %q", relayedText)
	}

	// 3. Hermes with 10 MiB+ multi-PDF automatically falls back to workspace file relay instead of blowing 16 MB gRPC limit.
	cmdHermesBig := map[string]any{
		"id":          "cmd-hermes-big",
		"agent_id":    "hermes-agent",
		"text":        "read large pdfs",
		"attachments": []any{map[string]any{"id": "att-pdf-1"}, map[string]any{"id": "att-pdf-2"}},
	}
	hermesParts, err := h.commandInputs(ctx, cmdHermesBig, map[string]any{"workspace": work})
	if err != nil {
		t.Fatalf("hermes large file relay failed: %v", err)
	}
	if len(hermesParts) != 2 || hermesParts[0].GetText() == nil || hermesParts[1].GetAttachment() == nil {
		t.Fatalf("expected first 5 MiB PDF inline and second 5 MiB PDF relayed via workspace file path, got %d parts", len(hermesParts))
	}
	if !strings.Contains(hermesParts[0].GetText().GetText(), "doc-2.pdf") || !strings.Contains(hermesParts[0].GetText().GetText(), ".astrorder/attachments/") {
		t.Fatalf("expected doc-2.pdf relayed in Hermes prompt, got %q", hermesParts[0].GetText().GetText())
	}
}

func TestVideoAttachmentsStageIntoTargetWorkspaceForAntigravityAndHermes(t *testing.T) {
	h, st, _, cleanup := setupTestServer(t, &mockDaemonServer{})
	defer cleanup()
	ctx := context.Background()
	h.attachmentsDir = t.TempDir()
	work := t.TempDir()
	h.resolver = targetfs.NewResolver(targetfs.ResolverOptions{Store: st, DefaultWorkspace: work, AllowedRoots: []string{work}})

	for _, ag := range []map[string]any{
		{"id": "agy-video", "kind": "antigravity", "name": "Antigravity", "status": "ready"},
		{"id": "hermes-video", "kind": "hermes", "name": "Hermes", "status": "ready"},
	} {
		if _, err := st.UpsertAgent(ctx, ag); err != nil {
			t.Fatal(err)
		}
	}

	mp4Bytes := []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0, 0, 0x02, 0, 'i', 's', 'o', 'm', 'm', 'p', '4', '1'}
	if err := os.WriteFile(filepath.Join(h.attachmentsDir, "clip.blob"), mp4Bytes, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddAttachment(ctx, map[string]any{
		"id":           "att-video",
		"name":         "Fancun_Rec_20261222_155207.mp4",
		"media_type":   "video/mp4",
		"storage_name": "clip.blob",
		"size":         len(mp4Bytes),
	}); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		cmdID   string
		agentID string
	}{
		{cmdID: "cmd-agy-video", agentID: "agy-video"},
		{cmdID: "cmd-hermes-video", agentID: "hermes-video"},
	} {
		t.Run(tc.agentID, func(t *testing.T) {
			parts, err := h.commandInputs(ctx, map[string]any{
				"id":          tc.cmdID,
				"agent_id":    tc.agentID,
				"text":        "拓扑能不能增加类似这样的3d版",
				"attachments": []any{map[string]any{"id": "att-video"}},
			}, map[string]any{"workspace": work})
			if err != nil {
				t.Fatalf("commandInputs failed for %s: %v", tc.agentID, err)
			}
			if len(parts) != 1 || parts[0].GetText() == nil {
				t.Fatalf("expected single relayed text part for %s, got %+v", tc.agentID, parts)
			}
			prompt := parts[0].GetText().GetText()
			if !strings.Contains(prompt, "Fancun_Rec_20261222_155207.mp4") || !strings.Contains(prompt, ".astrorder/attachments/") {
				t.Fatalf("missing staged video path in prompt: %q", prompt)
			}
		})
	}
}

func TestStagePathHelpersPreserveWindowsDriveRootsAndUNC(t *testing.T) {
	if got := normalizeStageParent(`D:\`); got != "D:/" {
		t.Fatalf("drive root normalized to %q, want D:/", got)
	}
	if got := normalizeStageParent(`C:\Users\luwei\ni\`); got != "C:/Users/luwei/ni" {
		t.Fatalf("windows dir normalized to %q", got)
	}
	if got := normalizeStageParent(`\\wsl.localhost\Ubuntu\work\`); got != "//wsl.localhost/Ubuntu/work" {
		t.Fatalf("unc dir normalized to %q", got)
	}
	if got := joinStagePath("D:/", "监控数据表.xls"); got != "D:/监控数据表.xls" {
		t.Fatalf("drive join got %q", got)
	}
	if got := joinStagePath("//wsl.localhost/Ubuntu/work/.astrorder/attachments/abc", "监控数据表.xls"); got != "//wsl.localhost/Ubuntu/work/.astrorder/attachments/abc/监控数据表.xls" {
		t.Fatalf("unc join got %q", got)
	}
}
