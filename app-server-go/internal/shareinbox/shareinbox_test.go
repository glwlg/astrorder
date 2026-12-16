package shareinbox

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/auth"
)

type stubAuthorizer struct {
	allow bool
}

func (s stubAuthorizer) AuthorizeBrowser(*http.Request) *auth.Error {
	if s.allow {
		return nil
	}
	return &auth.Error{Status: 401, Detail: "unauthorized"}
}

type stubPublisher struct {
	events []string
}

func (p *stubPublisher) Publish(_ context.Context, eventType string, _ map[string]any) error {
	p.events = append(p.events, eventType)
	return nil
}

type stubAttachmentSaver struct {
	saved []string
}

func (a *stubAttachmentSaver) SaveBytes(_ context.Context, rawName, rawMediaType string, data []byte) (map[string]any, error) {
	a.saved = append(a.saved, rawName+":"+rawMediaType)
	return map[string]any{
		"id":         "att-" + rawName,
		"name":       rawName,
		"media_type": rawMediaType,
		"size":       len(data),
		"url":        "/api/v1/attachments/att-" + rawName,
	}, nil
}

func buildTestWeChatZip(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	w1, err := zw.Create("chat_record.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w1.Write([]byte("张三 10:01\n请帮我看下今天运维变更单\n\n李四 10:02\n好的，附件我发给你"))

	w2, err := zw.Create("images/shot.png")
	if err != nil {
		t.Fatal(err)
	}
	// Minimal PNG signature
	_, _ = w2.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 1})

	// Zip-slip path must be safely ignored
	w3, err := zw.Create("../../evil.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w3.Write([]byte("should be ignored"))

	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestShareInboxIngestZipPromoteDismiss(t *testing.T) {
	dir := t.TempDir()
	pub := &stubPublisher{}
	saver := &stubAttachmentSaver{}
	svc, err := NewService(Options{
		StateDir:        dir,
		BaseURL:         "http://127.0.0.1:30001",
		Authorizer:      stubAuthorizer{allow: true},
		Publisher:       pub,
		AttachmentSaver: saver,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	// Verify endpoint.json written with token
	rawEndpoint, err := os.ReadFile(svc.EndpointFile())
	if err != nil {
		t.Fatalf("read endpoint.json: %v", err)
	}
	var ep EndpointInfo
	if err := json.Unmarshal(rawEndpoint, &ep); err != nil {
		t.Fatalf("unmarshal endpoint.json: %v", err)
	}
	if ep.Token != svc.Token() || ep.URL != "http://127.0.0.1:30001" {
		t.Fatalf("unexpected endpoint info: %+v", ep)
	}

	// Build multipart request simulating WeChat share with merged chat zip
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("source_app", "Weixin")
	_ = mw.WriteField("title", "运维群聊天记录")
	fw, err := mw.CreateFormFile("files", "wechat_chat.zip")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write(buildTestWeChatZip(t))
	_ = mw.Close()

	// Non-loopback token must be rejected when browser auth fails
	unauthSvc, _ := NewService(Options{
		StateDir:   dir,
		Authorizer: stubAuthorizer{allow: false},
	})
	badReq := httptest.NewRequest(http.MethodPost, BasePath+"/ingest", bytes.NewReader(body.Bytes()))
	badReq.Header.Set("Content-Type", mw.FormDataContentType())
	badReq.Header.Set(TokenHeaderName, unauthSvc.Token())
	badReq.RemoteAddr = "192.168.1.99:12345"
	badRec := httptest.NewRecorder()
	unauthSvc.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for non-loopback token, got %d", badRec.Code)
	}

	// Loopback with valid token must succeed even without browser cookie
	req := httptest.NewRequest(http.MethodPost, BasePath+"/ingest", bytes.NewReader(body.Bytes()))
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set(TokenHeaderName, svc.Token())
	req.RemoteAddr = "127.0.0.1:54321"
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	var ingestResp struct {
		OK   bool      `json:"ok"`
		Item ShareItem `json:"item"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ingestResp); err != nil {
		t.Fatal(err)
	}
	item := ingestResp.Item
	if !strings.Contains(item.ExtractedText, "请帮我看下今天运维变更单") {
		t.Fatalf("expected extracted WeChat transcript, got %q", item.ExtractedText)
	}
	if strings.Contains(item.ExtractedText, "should be ignored") {
		t.Fatalf("zip-slip entry leaked into ExtractedText!")
	}
	if len(item.Files) != 2 {
		t.Fatalf("expected 2 files (zip + extracted png), got %d: %+v", len(item.Files), item.Files)
	}
	var extractedImg ShareFile
	for _, f := range item.Files {
		if f.FromArchive && f.IsImage {
			extractedImg = f
		}
	}
	if extractedImg.ID == "" || extractedImg.Name != "shot.png" {
		t.Fatalf("expected extracted image shot.png, got %+v", item.Files)
	}
	if len(pub.events) != 1 || pub.events[0] != "share_inbox.received" {
		t.Fatalf("expected share_inbox.received event, got %v", pub.events)
	}

	// Fetch staged image preview
	fileReq := httptest.NewRequest(http.MethodGet, extractedImg.URL, nil)
	fileRec := httptest.NewRecorder()
	svc.ServeHTTP(fileRec, fileReq)
	if fileRec.Code != http.StatusOK || fileRec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("unexpected file preview response: %d %s", fileRec.Code, fileRec.Header().Get("Content-Type"))
	}

	// Promote extracted image into real Astrorder attachment
	promoteReq := httptest.NewRequest(
		http.MethodPost,
		BasePath+"/"+item.ID+"/promote-attachments",
		strings.NewReader(`{"file_ids":["`+extractedImg.ID+`"]}`),
	)
	promoteRec := httptest.NewRecorder()
	svc.ServeHTTP(promoteRec, promoteReq)
	if promoteRec.Code != http.StatusOK {
		t.Fatalf("promote failed: %d %s", promoteRec.Code, promoteRec.Body.String())
	}
	if len(saver.saved) != 1 || saver.saved[0] != "shot.png:image/png" {
		t.Fatalf("expected saved attachment shot.png:image/png, got %v", saver.saved)
	}

	// Dismiss item as routed
	dismissReq := httptest.NewRequest(
		http.MethodPost,
		BasePath+"/"+item.ID+"/dismiss",
		strings.NewReader(`{"status":"routed","routed_target":"session"}`),
	)
	dismissRec := httptest.NewRecorder()
	svc.ServeHTTP(dismissRec, dismissReq)
	if dismissRec.Code != http.StatusOK {
		t.Fatalf("dismiss failed: %d %s", dismissRec.Code, dismissRec.Body.String())
	}
	if pending := svc.List("pending"); len(pending) != 0 {
		t.Fatalf("expected 0 pending items after dismiss, got %d", len(pending))
	}

	// WeChat 4.x hardcodes Microsoft's SDK sample title; ensure it is stripped cleanly.
	item2, err := svc.Ingest(context.Background(), IngestPayload{
		SourceApp: "微信",
		Title:     "Win32 TransferTarget sample",
		Text:      "测试正文",
	})
	if err != nil {
		t.Fatalf("ingest placeholder title: %v", err)
	}
	if item2.Title != "" {
		t.Fatalf("expected placeholder title stripped, got %q", item2.Title)
	}

	// WeChat often saves PNG screenshots with a .jpg extension inside forwarded zips
	// or direct transfers; ensure actual PNG magic bytes win over .jpg extension/header.
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R'}
	var misnamedZip bytes.Buffer
	zw := zip.NewWriter(&misnamedZip)
	wMis, err := zw.Create("images/wechat_screenshot.jpg")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = wMis.Write(pngBytes)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	item3, err := svc.Ingest(context.Background(), IngestPayload{
		SourceApp: "微信",
		Files: []IngestFile{
			{Name: "聊天记录.zip", MediaType: "application/zip", Data: misnamedZip.Bytes()},
			{Name: "direct_shot.jpg", MediaType: "image/jpeg", Data: pngBytes},
		},
	})
	if err != nil {
		t.Fatalf("ingest misnamed images: %v", err)
	}
	var checkedZipImg, checkedDirectImg bool
	for _, f := range item3.Files {
		switch f.Name {
		case "wechat_screenshot.jpg":
			checkedZipImg = true
			if f.MediaType != "image/png" {
				t.Fatalf("expected zip PNG-in-JPG to sniff image/png, got %q", f.MediaType)
			}
		case "direct_shot.jpg":
			checkedDirectImg = true
			if f.MediaType != "image/png" {
				t.Fatalf("expected direct PNG-in-JPG to sniff image/png, got %q", f.MediaType)
			}
		}
	}
	if !checkedZipImg || !checkedDirectImg {
		t.Fatalf("missing expected misnamed image entries: %+v", item3.Files)
	}
}
