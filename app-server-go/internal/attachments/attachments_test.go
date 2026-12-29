package attachments

import (
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/auth"
)

type allowBrowser struct{}

func (allowBrowser) AuthorizeBrowser(*http.Request) *auth.Error { return nil }

type memoryStore struct {
	rows map[string]map[string]any
	err  error
}

func (s *memoryStore) AddAttachment(_ context.Context, payload map[string]any) (map[string]any, error) {
	if s.err != nil {
		return nil, s.err
	}
	row := map[string]any{}
	for key, value := range payload {
		row[key] = value
	}
	s.rows[row["id"].(string)] = row
	return row, nil
}

func (s *memoryStore) GetAttachment(_ context.Context, id string) (map[string]any, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.rows[id], nil
}

type eventRecorder struct{ names []string }

func (p *eventRecorder) Publish(_ context.Context, name string, _ map[string]any) error {
	p.names = append(p.names, name)
	return nil
}

func TestRegistrationsExposeAttachmentRoutes(t *testing.T) {
	registrations := Registrations()
	if len(registrations) != 4 || registrations[0].Path != "/api/v1/attachments" || registrations[1].Path != "/api/v1/attachments/tags" || registrations[2].Path != "/api/v1/attachments/{attachment_id}/tags" || registrations[3].Path != "/api/v1/attachments/{attachment_id}" {
		t.Fatalf("registrations=%#v", registrations)
	}
	for _, registration := range registrations {
		if registration.Kind != "http" || registration.Auth != "browser" || registration.Owner != "go-app" {
			t.Fatalf("registration=%#v", registration)
		}
	}
}

func TestAttachmentHTTPStreamsUploadAndDownload(t *testing.T) {
	root := t.TempDir()
	store := &memoryStore{rows: make(map[string]map[string]any)}
	publisher := &eventRecorder{}
	handler, err := NewHandler(Options{
		Authorizer: allowBrowser{}, Store: store, Publisher: publisher, Root: root,
		MaxSize: 1024, AllowedTypes: []string{"image/png", "text/plain"},
	})
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte{0x89, 'P', 'N', 'G', 0, 0xff, '\n'}
	request := multipartRequest(t, "报告 图.png", "image/png", payload, "")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("upload=%d %s", response.Code, response.Body.String())
	}
	var record map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	id := record["id"].(string)
	stored := store.rows[id]
	if stored == nil || stored["name"] != "报告 图.png" || stored["source_path"] != nil {
		t.Fatalf("stored=%#v", stored)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 || strings.HasPrefix(entries[0].Name(), ".") {
		t.Fatalf("files=%v err=%v", entries, err)
	}

	download := httptest.NewRequest(http.MethodGet, "/api/v1/attachments/"+id, nil)
	downloadResponse := httptest.NewRecorder()
	handler.ServeHTTP(downloadResponse, download)
	if downloadResponse.Code != 200 || !strings.Contains(downloadResponse.Header().Get("Content-Disposition"), "filename*=") || string(downloadResponse.Body.Bytes()) != string(payload) {
		t.Fatalf("download=%d headers=%v body=%v", downloadResponse.Code, downloadResponse.Header(), downloadResponse.Body.Bytes())
	}
	if len(publisher.names) != 1 || publisher.names[0] != "attachment.created" {
		t.Fatalf("events=%v", publisher.names)
	}

	metadataHandler, err := NewHandler(Options{Authorizer: allowBrowser{}, Store: store, Root: root, MaxSize: 1024, AllowedTypes: []string{"text/plain"}})
	if err != nil {
		t.Fatal(err)
	}
	metadataResponse := httptest.NewRecorder()
	metadataHandler.ServeHTTP(metadataResponse, multipartRequest(t, "note.txt", "text/plain", []byte("note"), `C:\private\note.txt`))
	if metadataResponse.Code != 201 {
		t.Fatalf("metadata upload=%d %s", metadataResponse.Code, metadataResponse.Body.String())
	}
	var metadata map[string]any
	if err := json.Unmarshal(metadataResponse.Body.Bytes(), &metadata); err != nil {
		t.Fatal(err)
	}
	if store.rows[metadata["id"].(string)]["source_path"] != `C:\private\note.txt` {
		t.Fatalf("source metadata=%#v", store.rows[metadata["id"].(string)])
	}
}

func TestAttachmentHTTPRejectsSourcePathOversizeAndTypeAndCleansFiles(t *testing.T) {
	root := t.TempDir()
	store := &memoryStore{rows: make(map[string]map[string]any)}
	handler, err := NewHandler(Options{Authorizer: allowBrowser{}, Store: store, Root: root, MaxSize: 4, AllowedTypes: []string{"text/plain"}})
	if err != nil {
		t.Fatal(err)
	}
	checks := []struct {
		name       string
		filename   string
		mediaType  string
		payload    []byte
		sourcePath string
		status     int
	}{
		{name: "source path invalid", filename: "a.txt", mediaType: "text/plain", payload: []byte("x"), sourcePath: `C:\secret\b.txt`, status: 400},
		{name: "oversize", filename: "a.txt", mediaType: "text/plain", payload: []byte("12345"), status: 413},
		{name: "type", filename: "a.png", mediaType: "image/png", payload: []byte("x"), status: 415},
	}
	if _, err := safeName("../a.txt"); err == nil {
		t.Fatal("path filename was accepted")
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, multipartRequest(t, check.filename, check.mediaType, check.payload, check.sourcePath))
			if response.Code != check.status || !strings.Contains(response.Body.String(), `"detail"`) {
				t.Fatalf("response=%d %s", response.Code, response.Body.String())
			}
		})
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("failed uploads left files=%v err=%v", entries, err)
	}
}

func TestAttachmentSQLFailureRollsBackPublishedBlobAndDownloadRejectsBadStorage(t *testing.T) {
	root := t.TempDir()
	store := &memoryStore{rows: make(map[string]map[string]any), err: io.ErrUnexpectedEOF}
	handler, err := NewHandler(Options{Authorizer: allowBrowser{}, Store: store, Root: root, MaxSize: 100, AllowedTypes: []string{"text/plain"}})
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, multipartRequest(t, "a.txt", "text/plain", []byte("data"), ""))
	if response.Code != 500 {
		t.Fatalf("upload=%d %s", response.Code, response.Body.String())
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("rollback files=%v err=%v", entries, err)
	}

	store.err = nil
	store.rows["bad"] = map[string]any{"id": "bad", "name": "bad", "media_type": "text/plain", "storage_name": "../outside"}
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/attachments/bad", nil))
	if response.Code != 404 {
		t.Fatalf("bad storage=%d %s", response.Code, response.Body.String())
	}
}

func multipartRequest(t *testing.T, filename, mediaType string, payload []byte, sourcePath string) *http.Request {
	t.Helper()
	var body strings.Builder
	writer := multipart.NewWriter(&body)
	if sourcePath != "" {
		if err := writer.WriteField("source_path", sourcePath); err != nil {
			t.Fatal(err)
		}
	}
	header := make(map[string][]string)
	header["Content-Disposition"] = []string{`form-data; name="file"; filename="` + filename + `"`}
	header["Content-Type"] = []string{mediaType}
	part, err := writer.CreatePart(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/attachments", strings.NewReader(body.String()))
	request.Header.Set("Content-Type", writer.FormDataContentType())
	return request
}

var _ = filepath.Separator

func TestAttachmentSniffsMisnamedImageMagicBytes(t *testing.T) {
	root := t.TempDir()
	store := &memoryStore{rows: make(map[string]map[string]any)}
	handler, err := NewHandler(Options{
		Authorizer: allowBrowser{},
		Store:      store,
		Root:       root,
		MaxSize:    4096,
		AllowedTypes: []string{
			"image/png",
			"image/jpeg",
			"image/webp",
			"application/octet-stream",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	h := handler.(*Handler)

	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R'}
	bmpBytes := []byte{'B', 'M', 0x36, 0, 0, 0, 0, 0, 0, 0, 0x36, 0, 0, 0, 40, 0, 0, 0}

	// 1. Multipart HTTP upload: PNG bytes named .jpg with declared image/jpeg -> stored as image/png
	resp := httptest.NewRecorder()
	handler.ServeHTTP(resp, multipartRequest(t, "wechat_shot.jpg", "image/jpeg", pngBytes, ""))
	if resp.Code != http.StatusCreated {
		t.Fatalf("upload=%d %s", resp.Code, resp.Body.String())
	}
	var uploaded map[string]any
	if err := json.Unmarshal(resp.Body.Bytes(), &uploaded); err != nil {
		t.Fatal(err)
	}
	if uploaded["media_type"] != "image/png" {
		t.Fatalf("expected sniffed image/png on multipart upload, got %v", uploaded["media_type"])
	}
	if store.rows[uploaded["id"].(string)]["media_type"] != "image/png" {
		t.Fatalf("expected persisted media_type=image/png, got %v", store.rows[uploaded["id"].(string)]["media_type"])
	}

	// 2. SaveBytes: PNG bytes declared as image/jpeg -> corrected to image/png
	saved, err := h.SaveBytes(context.Background(), "wechat.jpg", "image/jpeg", pngBytes)
	if err != nil {
		t.Fatalf("SaveBytes png-as-jpg: %v", err)
	}
	if saved["media_type"] != "image/png" {
		t.Fatalf("expected SaveBytes media_type=image/png, got %v", saved["media_type"])
	}

	// 3. SaveBytes: BMP bytes declared as image/jpeg when image/bmp is disallowed -> falls back to octet-stream instead of lying image/jpeg
	savedBMP, err := h.SaveBytes(context.Background(), "legacy.jpg", "image/jpeg", bmpBytes)
	if err != nil {
		t.Fatalf("SaveBytes bmp-as-jpg: %v", err)
	}
	if savedBMP["media_type"] != "application/octet-stream" {
		t.Fatalf("expected SaveBytes bmp fallback to application/octet-stream, got %v", savedBMP["media_type"])
	}
}

func TestAttachmentHTTPAllowsVideoAndServesRangeAndHead(t *testing.T) {
	root := t.TempDir()
	store := &memoryStore{rows: make(map[string]map[string]any)}
	handler, err := NewHandler(Options{
		Authorizer:   allowBrowser{},
		Store:        store,
		Root:         root,
		MaxSize:      4096,
		AllowedTypes: []string{"video/mp4"},
	})
	if err != nil {
		t.Fatal(err)
	}
	mp4Bytes := []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0, 0, 0x02, 0, 'i', 's', 'o', 'm', 'm', 'p', '4', '1'}
	uploadResp := httptest.NewRecorder()
	handler.ServeHTTP(uploadResp, multipartRequest(t, "Fancun_Rec_20261222_155207.mp4", "video/mp4", mp4Bytes, ""))
	if uploadResp.Code != http.StatusCreated {
		t.Fatalf("video upload=%d %s", uploadResp.Code, uploadResp.Body.String())
	}
	var record map[string]any
	if err := json.Unmarshal(uploadResp.Body.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	if record["media_type"] != "video/mp4" {
		t.Fatalf("expected video/mp4 media_type, got %v", record["media_type"])
	}
	id := record["id"].(string)

	// HEAD request for browser <video> probing
	headResp := httptest.NewRecorder()
	handler.ServeHTTP(headResp, httptest.NewRequest(http.MethodHead, "/api/v1/attachments/"+id, nil))
	if headResp.Code != http.StatusOK || headResp.Header().Get("Content-Type") != "video/mp4" || headResp.Header().Get("Accept-Ranges") != "bytes" {
		t.Fatalf("head=%d headers=%v", headResp.Code, headResp.Header())
	}
	if !strings.HasPrefix(headResp.Header().Get("Content-Disposition"), "inline") {
		t.Fatalf("expected inline Content-Disposition for video, got %q", headResp.Header().Get("Content-Disposition"))
	}

	// Range request for seeking / iOS Safari video playback
	rangeReq := httptest.NewRequest(http.MethodGet, "/api/v1/attachments/"+id, nil)
	rangeReq.Header.Set("Range", "bytes=4-11")
	rangeResp := httptest.NewRecorder()
	handler.ServeHTTP(rangeResp, rangeReq)
	if rangeResp.Code != http.StatusPartialContent || rangeResp.Body.String() != "ftypisom" || rangeResp.Header().Get("Content-Range") != "bytes 4-11/24" {
		t.Fatalf("range=%d headers=%v body=%q", rangeResp.Code, rangeResp.Header(), rangeResp.Body.String())
	}

	// Explicit download=1 keeps attachment disposition
	dlResp := httptest.NewRecorder()
	handler.ServeHTTP(dlResp, httptest.NewRequest(http.MethodGet, "/api/v1/attachments/"+id+"?download=1", nil))
	if dlResp.Code != http.StatusOK || !strings.HasPrefix(dlResp.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("download=%d headers=%v", dlResp.Code, dlResp.Header())
	}
}
