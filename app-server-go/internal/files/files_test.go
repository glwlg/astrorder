package files

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/targetfs"
)

type allowBrowser struct{}

func (allowBrowser) AuthorizeBrowser(*http.Request) *auth.Error { return nil }

type fakeStore struct {
	session    map[string]any
	connection map[string]any
}

func (s fakeStore) FindSessionByID(context.Context, string) (map[string]any, error) {
	return s.session, nil
}
func (s fakeStore) GetSSHConnection(context.Context, string) (map[string]any, error) {
	return s.connection, nil
}

type eventRecorder struct{ events []string }

func (p *eventRecorder) Publish(_ context.Context, event string, _ map[string]any) error {
	p.events = append(p.events, event)
	return nil
}

type openRecorder struct{ path, action string }

func (o *openRecorder) Open(_ context.Context, path, action string) error {
	o.path, o.action = path, action
	return nil
}

func TestRegistrationsExposeAllOwnedRoutes(t *testing.T) {
	registrations := Registrations()
	if len(registrations) != 11 {
		t.Fatalf("registrations=%d: %#v", len(registrations), registrations)
	}
	for _, registration := range registrations {
		if registration.Kind != "http" || registration.Auth != "browser" || registration.Owner != "go-app" {
			t.Fatalf("invalid registration: %#v", registration)
		}
	}
}

func TestFilesHTTPBlackBoxLocalRoutes(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "目录"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "目录", "file one.txt"), []byte("hello\x00world"), 0o600); err != nil {
		t.Fatal(err)
	}
	publisher := &eventRecorder{}
	opener := &openRecorder{}
	handler := testHandler(root, fakeStore{}, publisher, opener)

	response := call(t, handler, http.MethodGet, "/api/v1/files/tree?path="+queryEscape(root)+"&depth=2", nil)
	if response.Code != 200 || !strings.Contains(response.Body.String(), "file one.txt") || !strings.Contains(response.Body.String(), "目录") {
		t.Fatalf("tree=%d %s", response.Code, response.Body.String())
	}
	response = call(t, handler, http.MethodGet, "/api/v1/files/search?q=one&session_id=session", nil)
	if response.Code != 404 {
		t.Fatalf("unknown session must fail closed: %d %s", response.Code, response.Body.String())
	}
	response = call(t, handler, http.MethodGet, "/api/v1/files/search?q=one", nil)
	if response.Code != 200 || !strings.Contains(response.Body.String(), "file one.txt") {
		t.Fatalf("default search=%d %s", response.Code, response.Body.String())
	}

	body := `{"parent_path":` + quote(root) + `,"name":"new dir"}`
	response = call(t, handler, http.MethodPost, "/api/v1/files/mkdir", strings.NewReader(body))
	if response.Code != 200 {
		t.Fatalf("mkdir=%d %s", response.Code, response.Body.String())
	}
	if _, err := os.Stat(filepath.Join(root, "new dir")); err != nil {
		t.Fatal(err)
	}

	body = `{"workspace":` + quote(root) + `,"paths":["目录/file one.txt","missing.txt","new dir"]}`
	response = call(t, handler, http.MethodPost, "/api/v1/files/exists", strings.NewReader(body))
	if response.Code != 200 || !strings.Contains(response.Body.String(), "目录/file one.txt") || strings.Contains(response.Body.String(), "missing.txt") || strings.Contains(response.Body.String(), "new dir") {
		t.Fatalf("exists=%d %s", response.Code, response.Body.String())
	}

	response = call(t, handler, http.MethodGet, "/api/v1/files/raw?download=true&path="+queryEscape(filepath.Join(root, "目录", "file one.txt")), nil)
	if response.Code != 200 || response.Body.String() != "hello\x00world" || !strings.Contains(response.Header().Get("Content-Disposition"), "file one.txt") {
		t.Fatalf("raw=%d headers=%v body=%q", response.Code, response.Header(), response.Body.Bytes())
	}

	content := "line 1\n第二行"
	body = `{"path":` + quote(filepath.Join(root, "目录", "save.go")) + `,"content":` + quote(content) + `}`
	response = call(t, handler, http.MethodPost, "/api/v1/system/write-file", strings.NewReader(body))
	if response.Code != 200 {
		t.Fatalf("write=%d %s", response.Code, response.Body.String())
	}
	got, err := os.ReadFile(filepath.Join(root, "目录", "save.go"))
	if err != nil || string(got) != content {
		t.Fatalf("written=%q err=%v", got, err)
	}

	body = `{"path":` + quote(filepath.Join(root, "目录", "save.go")) + `,"action":"reveal"}`
	response = call(t, handler, http.MethodPost, "/api/v1/system/open-file", strings.NewReader(body))
	if response.Code != 200 || opener.path != filepath.Join(root, "目录", "save.go") || opener.action != "reveal" {
		t.Fatalf("open=%d %s recorder=%+v", response.Code, response.Body.String(), opener)
	}
	if !reflect.DeepEqual(publisher.events, []string{"files.changed", "files.changed"}) {
		t.Fatalf("events=%v", publisher.events)
	}
}

func TestFilesHTTPRejectsUnknownRemoteWithoutLocalFallback(t *testing.T) {
	root := t.TempDir()
	secret := filepath.Join(root, "secret.txt")
	if err := os.WriteFile(secret, []byte("must-not-read"), 0o600); err != nil {
		t.Fatal(err)
	}
	handler := testHandler(root, fakeStore{}, nil, nil)
	response := call(t, handler, http.MethodGet, "/api/v1/files/raw?path="+queryEscape(secret)+"&connection_id=missing", nil)
	if response.Code != 404 || strings.Contains(response.Body.String(), "must-not-read") {
		t.Fatalf("remote fallback=%d %s", response.Code, response.Body.String())
	}
}

func TestFilesHTTPRejectsScopeEscapeAndInvalidJSON(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	handler := testHandler(root, fakeStore{}, nil, nil)
	response := call(t, handler, http.MethodGet, "/api/v1/files/raw?path="+queryEscape(outside), nil)
	if response.Code != 403 || !strings.Contains(response.Body.String(), `"detail"`) {
		t.Fatalf("scope=%d %s", response.Code, response.Body.String())
	}
	response = call(t, handler, http.MethodPost, "/api/v1/files/mkdir", strings.NewReader("{"))
	if response.Code != 400 || response.Body.String() != "{\"detail\":\"Invalid JSON\"}\n" {
		t.Fatalf("json=%d %q", response.Code, response.Body.String())
	}
}

func TestFilesHTTPAllowsTempDirsAndSkipsForbiddenInExists(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "workspace")
	outside := filepath.Join(base, "outside.txt")
	inWs := filepath.Join(ws, "note.txt")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inWs, []byte("in-ws"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Even when strict scope rejects `outside`, /api/v1/files/exists skips forbidden entries
	//    instead of failing the entire batch containing valid workspace files.
	strictHandler := testHandler(ws, fakeStore{}, nil, nil)
	existsBody := `{"workspace":` + quote(ws) + `,"paths":[` + quote(outside) + `,` + quote(inWs) + `]}`
	res := call(t, strictHandler, http.MethodPost, "/api/v1/files/exists", strings.NewReader(existsBody))
	var existsResp struct {
		Existing []string `json:"existing"`
	}
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &existsResp) != nil || !reflect.DeepEqual(existsResp.Existing, []string{inWs}) {
		t.Fatalf("mixed exists failed: %d %s", res.Code, res.Body.String())
	}

	// 2. When AllowTempDirs is enabled (matching production httpapi), files in os.TempDir()
	//    work across /api/v1/files/exists, /api/v1/files/tree, and /api/v1/files/raw.
	tmpDir, err := os.MkdirTemp("", "astrorder-http-temp-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmpDir) })
	tmpReport := filepath.Join(tmpDir, "temp-report.txt")
	if err := os.WriteFile(tmpReport, []byte("temp-report-body"), 0o600); err != nil {
		t.Fatal(err)
	}

	tempResolver := targetfs.NewResolver(targetfs.ResolverOptions{
		Store:            fakeStore{},
		DefaultWorkspace: ws,
		AllowedRoots:     []string{ws},
		AllowTempDirs:    true,
		LocalStageRoots:  []string{ws},
	})
	tempHandler := NewHandler(Options{Authorizer: allowBrowser{}, Resolver: tempResolver, StagingRoot: filepath.Join(ws, "stage")})

	existsTempBody := `{"workspace":` + quote(ws) + `,"paths":[` + quote(tmpReport) + `]}`
	res = call(t, tempHandler, http.MethodPost, "/api/v1/files/exists", strings.NewReader(existsTempBody))
	var tempExistsResp struct {
		Existing []string `json:"existing"`
	}
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &tempExistsResp) != nil || !reflect.DeepEqual(tempExistsResp.Existing, []string{tmpReport}) {
		t.Fatalf("temp exists failed: %d %s", res.Code, res.Body.String())
	}

	res = call(t, tempHandler, http.MethodGet, "/api/v1/files/tree?depth=2&path="+queryEscape(tmpDir), nil)
	if res.Code != 200 || !strings.Contains(res.Body.String(), `"temp-report.txt"`) {
		t.Fatalf("temp tree failed: %d %s", res.Code, res.Body.String())
	}

	res = call(t, tempHandler, http.MethodGet, "/api/v1/files/raw?download=true&path="+queryEscape(tmpReport), nil)
	if res.Code != 200 || res.Body.String() != "temp-report-body" {
		t.Fatalf("temp raw failed: %d %q", res.Code, res.Body.String())
	}
}

func TestFilesRawSupportsVideoRangeAndHead(t *testing.T) {
	root := t.TempDir()
	videoPath := filepath.Join(root, "demo.mp4")
	payload := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	if err := os.WriteFile(videoPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	handler := testHandler(root, fakeStore{}, &eventRecorder{}, &openRecorder{})
	rawURL := "/api/v1/files/raw?path=" + queryEscape(videoPath)

	// HEAD request returns video MIME type, Accept-Ranges, Content-Length, and empty body.
	headRes := call(t, handler, http.MethodHead, rawURL, nil)
	if headRes.Code != http.StatusOK {
		t.Fatalf("HEAD status=%d body=%s", headRes.Code, headRes.Body.String())
	}
	if headRes.Header().Get("Content-Type") != "video/mp4" {
		t.Fatalf("HEAD Content-Type=%q, want video/mp4", headRes.Header().Get("Content-Type"))
	}
	if headRes.Header().Get("Accept-Ranges") != "bytes" {
		t.Fatalf("HEAD Accept-Ranges=%q, want bytes", headRes.Header().Get("Accept-Ranges"))
	}
	if headRes.Header().Get("Content-Length") != "36" || headRes.Body.Len() != 0 {
		t.Fatalf("HEAD len=%q body=%d", headRes.Header().Get("Content-Length"), headRes.Body.Len())
	}

	// iOS Safari initial probe: Range: bytes=0-1 -> 206 Partial Content.
	req := httptest.NewRequest(http.MethodGet, rawURL, nil)
	req.Header.Set("Range", "bytes=0-1")
	probeRes := httptest.NewRecorder()
	handler.ServeHTTP(probeRes, req)
	if probeRes.Code != http.StatusPartialContent {
		t.Fatalf("Range 0-1 status=%d body=%q", probeRes.Code, probeRes.Body.String())
	}
	if probeRes.Header().Get("Content-Range") != "bytes 0-1/36" || probeRes.Body.String() != "01" {
		t.Fatalf("Range 0-1 headers=%v body=%q", probeRes.Header(), probeRes.Body.String())
	}

	// Mid-file seek range: Range: bytes=10-15 -> "abcdef".
	req = httptest.NewRequest(http.MethodGet, rawURL, nil)
	req.Header.Set("Range", "bytes=10-15")
	midRes := httptest.NewRecorder()
	handler.ServeHTTP(midRes, req)
	if midRes.Code != http.StatusPartialContent || midRes.Body.String() != "abcdef" || midRes.Header().Get("Content-Range") != "bytes 10-15/36" {
		t.Fatalf("Range 10-15 status=%d headers=%v body=%q", midRes.Code, midRes.Header(), midRes.Body.String())
	}

	// Out-of-bounds range -> 416 Range Not Satisfiable.
	req = httptest.NewRequest(http.MethodGet, rawURL, nil)
	req.Header.Set("Range", "bytes=999-1000")
	badRes := httptest.NewRecorder()
	handler.ServeHTTP(badRes, req)
	if badRes.Code != http.StatusRequestedRangeNotSatisfiable || badRes.Header().Get("Content-Range") != "bytes */36" {
		t.Fatalf("Range 999-1000 status=%d headers=%v", badRes.Code, badRes.Header())
	}
}

func TestFilesTreeHideHiddenAndManualHiddenNavigation(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{
		"workspace",
		".config",
		".config/sub",
		".cache",
		"$Recycle.Bin",
		"System Volume Information",
		"lost+found",
		"FOUND.000",
	} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	handler := testHandler(root, fakeStore{}, nil, nil)

	// Default tree (code explorer) still includes dot-directories like .config.
	defaultRes := call(t, handler, http.MethodGet, "/api/v1/files/tree?depth=1&path="+queryEscape(root), nil)
	if defaultRes.Code != http.StatusOK || !strings.Contains(defaultRes.Body.String(), `".config"`) {
		t.Fatalf("default tree should keep .config: %d %s", defaultRes.Code, defaultRes.Body.String())
	}

	// Picker tree (hide_hidden=1) hides dot-folders and Windows/Linux system junk folders.
	pickerRes := call(t, handler, http.MethodGet, "/api/v1/files/tree?depth=1&hide_hidden=1&path="+queryEscape(root), nil)
	if pickerRes.Code != http.StatusOK {
		t.Fatalf("picker tree=%d %s", pickerRes.Code, pickerRes.Body.String())
	}
	var listed targetfs.ListResult
	if err := json.Unmarshal(pickerRes.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(listed.Items))
	for _, item := range listed.Items {
		names = append(names, item.Name)
	}
	if !reflect.DeepEqual(names, []string{"workspace"}) {
		t.Fatalf("hide_hidden=1 items=%v, want [workspace]", names)
	}

	// Manual navigation directly into a hidden directory still succeeds even with hide_hidden=1.
	hiddenTarget := filepath.Join(root, ".config")
	manualRes := call(t, handler, http.MethodGet, "/api/v1/files/tree?depth=1&hide_hidden=1&path="+queryEscape(hiddenTarget), nil)
	if manualRes.Code != http.StatusOK {
		t.Fatalf("manual hidden dir=%d %s", manualRes.Code, manualRes.Body.String())
	}
	var hiddenListed targetfs.ListResult
	if err := json.Unmarshal(manualRes.Body.Bytes(), &hiddenListed); err != nil {
		t.Fatal(err)
	}
	if filepath.Clean(hiddenListed.Root) != filepath.Clean(hiddenTarget) || len(hiddenListed.Items) != 1 || hiddenListed.Items[0].Name != "sub" {
		t.Fatalf("unexpected manual hidden listing: %+v", hiddenListed)
	}
}

func TestExistsReturnsFreshMtimesAndRawEmitsMtimeHeader(t *testing.T) {
	root := t.TempDir()
	sqlDir := filepath.Join(root, "backend", "migrations", "automation-rules")
	if err := os.MkdirAll(sqlDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sqlPath := filepath.Join(sqlDir, "record-applied.sql")
	if err := os.WriteFile(sqlPath, []byte("INSERT INTO schema_migrations VALUES ('001');\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t1 := time.Date(2026, 12, 4, 5, 0, 0, 0, time.UTC)
	if err := os.Chtimes(sqlPath, t1, t1); err != nil {
		t.Fatal(err)
	}

	handler := testHandler(root, fakeStore{}, nil, nil)
	relPath := "backend/migrations/automation-rules/record-applied.sql"

	// 1. Initial POST /api/v1/files/exists returns mtimes[relPath] == t1.
	body1 := `{"workspace":` + quote(root) + `,"paths":[` + quote(relPath) + `]}`
	res1 := call(t, handler, http.MethodPost, "/api/v1/files/exists", strings.NewReader(body1))
	if res1.Code != http.StatusOK {
		t.Fatalf("exists #1 status=%d body=%s", res1.Code, res1.Body.String())
	}
	var parsed1 struct {
		Existing []string         `json:"existing"`
		Mtimes   map[string]int64 `json:"mtimes"`
	}
	if err := json.Unmarshal(res1.Body.Bytes(), &parsed1); err != nil {
		t.Fatal(err)
	}
	if parsed1.Mtimes[relPath] != t1.UnixMilli() {
		t.Fatalf("mtimes[relPath]=%d, want %d", parsed1.Mtimes[relPath], t1.UnixMilli())
	}

	// 2. Update the file on disk (new mtime t2 > t1) within the 60s cache window.
	if err := os.WriteFile(sqlPath, []byte("INSERT INTO schema_migrations VALUES ('002');\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t2 := t1.Add(35 * time.Minute)
	if err := os.Chtimes(sqlPath, t2, t2); err != nil {
		t.Fatal(err)
	}

	// 3. POST /api/v1/files/exists with fresh=true bypasses the 60s cache and returns t2.
	bodyFresh := `{"workspace":` + quote(root) + `,"paths":[` + quote(relPath) + `],"fresh":true}`
	resFresh := call(t, handler, http.MethodPost, "/api/v1/files/exists", strings.NewReader(bodyFresh))
	if resFresh.Code != http.StatusOK {
		t.Fatalf("exists fresh status=%d body=%s", resFresh.Code, resFresh.Body.String())
	}
	var parsedFresh struct {
		Existing []string         `json:"existing"`
		Mtimes   map[string]int64 `json:"mtimes"`
	}
	if err := json.Unmarshal(resFresh.Body.Bytes(), &parsedFresh); err != nil {
		t.Fatal(err)
	}
	if parsedFresh.Mtimes[relPath] != t2.UnixMilli() {
		t.Fatalf("fresh mtimes[relPath]=%d, want %d", parsedFresh.Mtimes[relPath], t2.UnixMilli())
	}

	// 4. Both HEAD and GET /api/v1/files/raw emit X-Astrorder-File-Mtime-Ms == t2.
	wantHeader := strconv.FormatInt(t2.UnixMilli(), 10)
	headRes := call(t, handler, http.MethodHead, "/api/v1/files/raw?path="+queryEscape(sqlPath), nil)
	if headRes.Code != http.StatusOK {
		t.Fatalf("HEAD raw status=%d", headRes.Code)
	}
	if got := headRes.Header().Get(headerFileMtimeMs); got != wantHeader {
		t.Fatalf("HEAD %s=%q, want %q", headerFileMtimeMs, got, wantHeader)
	}
	getRes := call(t, handler, http.MethodGet, "/api/v1/files/raw?path="+queryEscape(sqlPath), nil)
	if getRes.Code != http.StatusOK {
		t.Fatalf("GET raw status=%d", getRes.Code)
	}
	if got := getRes.Header().Get(headerFileMtimeMs); got != wantHeader {
		t.Fatalf("GET %s=%q, want %q", headerFileMtimeMs, got, wantHeader)
	}
}

type fakeRemoteStageFS struct {
	targetfs.FileSystem
	statInfo   targetfs.Info
	stagedPath string
	stageCalls int
	stageDest  string
}

func (f *fakeRemoteStageFS) Stat(context.Context, string) (targetfs.Info, error) {
	return f.statInfo, nil
}

func (f *fakeRemoteStageFS) Stage(_ context.Context, req targetfs.StageRequest) (targetfs.StageResult, error) {
	f.stageCalls++
	f.stageDest = req.Destination
	return targetfs.StageResult{Paths: []string{f.stagedPath}}, nil
}

func TestOpenFileStagesRemoteTargetBeforeInvokingNativeOpener(t *testing.T) {
	root := t.TempDir()
	stagedFile := filepath.Join(root, "stage", "copy-1", "汇报.pptx")
	remoteFS := &fakeRemoteStageFS{
		statInfo: targetfs.Info{
			Path:  "/home/dev/汇报.pptx",
			Name:  "汇报.pptx",
			IsDir: false,
		},
		stagedPath: stagedFile,
	}
	opener := &openRecorder{}
	handler := &Handler{
		options: Options{
			Authorizer:  allowBrowser{},
			Opener:      opener,
			StagingRoot: filepath.Join(root, "stage"),
		},
	}
	handler.resolveOverride = func(_ context.Context, _, sessionID, connID string) (targetfs.Resolved, error) {
		if sessionID != "sess-1" || connID != "ssh:prod" {
			t.Fatalf("unexpected resolve args: session=%q conn=%q", sessionID, connID)
		}
		return targetfs.Resolved{
			FileSystem:   remoteFS,
			ConnectionID: connID,
			Kind:         "ssh",
		}, nil
	}

	body := `{"path":"/home/dev/汇报.pptx","action":"open","session_id":"sess-1","connection_id":"ssh:prod"}`
	res := call(t, handler, http.MethodPost, "/api/v1/system/open-file", strings.NewReader(body))
	if res.Code != http.StatusOK {
		t.Fatalf("remote open-file status=%d body=%s", res.Code, res.Body.String())
	}
	if remoteFS.stageCalls != 1 || remoteFS.stageDest != filepath.Join(root, "stage") {
		t.Fatalf("expected remote file staged once into %q, got calls=%d dest=%q", filepath.Join(root, "stage"), remoteFS.stageCalls, remoteFS.stageDest)
	}
	if opener.path != stagedFile || opener.action != "open" {
		t.Fatalf("opener got path=%q action=%q, want %q/open", opener.path, opener.action, stagedFile)
	}
	var payload map[string]any
	if err := json.Unmarshal(res.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["opened"] != stagedFile || payload["staged"] != true {
		t.Fatalf("unexpected response payload: %#v", payload)
	}

	// Remote directories must be rejected cleanly instead of staging whole trees.
	remoteFS.statInfo = targetfs.Info{Path: "/home/dev/slides", Name: "slides", IsDir: true}
	dirRes := call(t, handler, http.MethodPost, "/api/v1/system/open-file", strings.NewReader(body))
	if dirRes.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for remote directory open, got %d %s", dirRes.Code, dirRes.Body.String())
	}
}

func TestFilesRawEnforcesSandboxCSPAndNosniff(t *testing.T) {
	root := t.TempDir()
	fixtures := []struct {
		name      string
		body      string
		expectCSP bool
	}{
		{name: "poc.html", body: "<html><body><script>alert(1)</script></body></html>", expectCSP: true},
		{name: "poc.htm", body: "<html><body>hi</body></html>", expectCSP: true},
		{name: "poc.xhtml", body: "<html xmlns='http://www.w3.org/1999/xhtml'></html>", expectCSP: true},
		{name: "icon.svg", body: `<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"></svg>`, expectCSP: true},
		{name: "feed.xml", body: `<?xml version="1.0"?><root/>`, expectCSP: true},
		{name: "sniffed_no_ext", body: "<!DOCTYPE html><html><script>alert(1)</script></html>", expectCSP: true},
		{name: "notes.txt", body: "plain text content", expectCSP: false},
		{name: "clip.mp4", body: "0123456789abcdef", expectCSP: false},
	}
	for _, f := range fixtures {
		if err := os.WriteFile(filepath.Join(root, f.name), []byte(f.body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	handler := testHandler(root, fakeStore{}, nil, nil)

	for _, f := range fixtures {
		rawURL := "/api/v1/files/raw?path=" + queryEscape(filepath.Join(root, f.name))

		// Verify GET response headers
		res := call(t, handler, http.MethodGet, rawURL, nil)
		if res.Code != http.StatusOK {
			t.Fatalf("%s GET status=%d body=%s", f.name, res.Code, res.Body.String())
		}
		if got := res.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("%s GET X-Content-Type-Options=%q, want nosniff", f.name, got)
		}
		if got := res.Header().Get("Referrer-Policy"); got != "no-referrer" {
			t.Fatalf("%s GET Referrer-Policy=%q, want no-referrer", f.name, got)
		}
		csp := res.Header().Get("Content-Security-Policy")
		if f.expectCSP {
			if !strings.Contains(csp, "sandbox") || !strings.Contains(csp, "default-src 'none'") {
				t.Fatalf("%s GET Content-Security-Policy=%q, want strict sandbox CSP", f.name, csp)
			}
			if strings.Contains(csp, "allow-scripts") || strings.Contains(csp, "allow-same-origin") {
				t.Fatalf("%s GET Content-Security-Policy=%q must NOT grant allow-scripts or allow-same-origin", f.name, csp)
			}
		} else if csp != "" {
			t.Fatalf("%s GET unexpected CSP=%q for non-scriptable file", f.name, csp)
		}

		// Verify HEAD response headers match security policy
		headRes := call(t, handler, http.MethodHead, rawURL, nil)
		if headRes.Code != http.StatusOK {
			t.Fatalf("%s HEAD status=%d", f.name, headRes.Code)
		}
		if got := headRes.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("%s HEAD X-Content-Type-Options=%q, want nosniff", f.name, got)
		}
		if f.expectCSP && filepath.Ext(f.name) != "" {
			headCSP := headRes.Header().Get("Content-Security-Policy")
			if !strings.Contains(headCSP, "sandbox") || !strings.Contains(headCSP, "default-src 'none'") {
				t.Fatalf("%s HEAD Content-Security-Policy=%q, want strict sandbox CSP", f.name, headCSP)
			}
		}
	}

	// Verify Range request on SVG also carries strict sandbox CSP + nosniff.
	svgURL := "/api/v1/files/raw?path=" + queryEscape(filepath.Join(root, "icon.svg"))
	req := httptest.NewRequest(http.MethodGet, svgURL, nil)
	req.Header.Set("Range", "bytes=0-15")
	rangeRes := httptest.NewRecorder()
	handler.ServeHTTP(rangeRes, req)
	if rangeRes.Code != http.StatusPartialContent {
		t.Fatalf("SVG Range status=%d", rangeRes.Code)
	}
	if got := rangeRes.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("SVG Range nosniff=%q", got)
	}
	if got := rangeRes.Header().Get("Content-Security-Policy"); !strings.Contains(got, "sandbox") || !strings.Contains(got, "default-src 'none'") {
		t.Fatalf("SVG Range CSP=%q", got)
	}
}

func TestWriteFileHardeningExtensionsPermissionsLargeBodyAndConflict(t *testing.T) {
	root := t.TempDir()
	handler := testHandler(root, fakeStore{}, &eventRecorder{}, nil)

	// 1. Broadened text extensions and extensionless/dotfile text names succeed.
	for _, rel := range []string{
		"App.java", "Comp.vue", "App.svelte", "index.php", "data.csv", "data.tsv",
		"Makefile", "Dockerfile", "Dockerfile.prod", "LICENSE", "README", "CODEOWNERS",
		".gitignore", ".env.local", ".env.example", "go.mod", "api.proto", "schema.graphql",
	} {
		target := filepath.Join(root, rel)
		body := `{"path":` + quote(target) + `,"content":"hello\n"}`
		res := call(t, handler, http.MethodPost, "/api/v1/system/write-file", strings.NewReader(body))
		if res.Code != http.StatusOK {
			t.Fatalf("write allowed text %s failed: %d %s", rel, res.Code, res.Body.String())
		}
	}

	// 2. Binary extensions are rejected with 403.
	for _, rel := range []string{"evil.exe", "lib.so", "pic.png", "doc.pdf", "arch.zip", "app.wasm", "db.sqlite", "book.xlsx", "README.pdf"} {
		target := filepath.Join(root, rel)
		body := `{"path":` + quote(target) + `,"content":"abc"}`
		res := call(t, handler, http.MethodPost, "/api/v1/system/write-file", strings.NewReader(body))
		if res.Code != http.StatusForbidden {
			t.Fatalf("binary extension %s expected 403, got %d %s", rel, res.Code, res.Body.String())
		}
	}

	// 3. Content with NUL byte is rejected with 400.
	nulBody := `{"path":` + quote(filepath.Join(root, "bad.txt")) + `,"content":"abc\u0000def"}`
	nulRes := call(t, handler, http.MethodPost, "/api/v1/system/write-file", strings.NewReader(nulBody))
	if nulRes.Code != http.StatusBadRequest {
		t.Fatalf("NUL content expected 400, got %d %s", nulRes.Code, nulRes.Body.String())
	}

	// 4. Existing file permissions (+x) are preserved across writes.
	scriptPath := filepath.Join(root, "run.sh")
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\necho v1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	res := call(t, handler, http.MethodPost, "/api/v1/system/write-file", strings.NewReader(`{"path":`+quote(scriptPath)+`,"content":"#!/bin/sh\necho v2\n"}`))
	if res.Code != http.StatusOK {
		t.Fatalf("write script failed: %d %s", res.Code, res.Body.String())
	}
	var writeResp struct {
		Status  string `json:"status"`
		Path    string `json:"path"`
		MtimeMs int64  `json:"mtime_ms"`
		SHA256  string `json:"sha256"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &writeResp); err != nil {
		t.Fatal(err)
	}
	wantSum := sha256.Sum256([]byte("#!/bin/sh\necho v2\n"))
	if writeResp.Status != "ok" || writeResp.MtimeMs <= 0 || writeResp.SHA256 != hex.EncodeToString(wantSum[:]) {
		t.Fatalf("unexpected write response: %+v", writeResp)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(scriptPath)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0o111 == 0 {
			t.Fatalf("executable bit stripped: mode=%o", info.Mode().Perm())
		}
	}

	// 5. Optimistic concurrency conflict returns 409 with current_mtime_ms and current_sha256.
	staleMtime := writeResp.MtimeMs - 5000
	conflictReq := `{"path":` + quote(scriptPath) + `,"content":"#!/bin/sh\necho overwrite\n","expected_mtime_ms":` + strconv.FormatInt(staleMtime, 10) + `}`
	conflictRes := call(t, handler, http.MethodPost, "/api/v1/system/write-file", strings.NewReader(conflictReq))
	if conflictRes.Code != http.StatusConflict {
		t.Fatalf("stale mtime expected 409, got %d %s", conflictRes.Code, conflictRes.Body.String())
	}
	var conflictBody struct {
		Detail         string `json:"detail"`
		Code           string `json:"code"`
		CurrentMtimeMs int64  `json:"current_mtime_ms"`
		CurrentSHA256  string `json:"current_sha256"`
	}
	if err := json.Unmarshal(conflictRes.Body.Bytes(), &conflictBody); err != nil {
		t.Fatal(err)
	}
	if conflictBody.Code != "file_conflict" || conflictBody.CurrentMtimeMs != writeResp.MtimeMs || conflictBody.CurrentSHA256 != writeResp.SHA256 {
		t.Fatalf("unexpected 409 body: %+v", conflictBody)
	}
	// Stale expected_sha256 also returns 409.
	shaConflictReq := `{"path":` + quote(scriptPath) + `,"content":"#!/bin/sh\necho overwrite\n","expected_sha256":"0000000000000000000000000000000000000000000000000000000000000000"}`
	shaConflictRes := call(t, handler, http.MethodPost, "/api/v1/system/write-file", strings.NewReader(shaConflictReq))
	if shaConflictRes.Code != http.StatusConflict {
		t.Fatalf("stale sha256 expected 409, got %d %s", shaConflictRes.Code, shaConflictRes.Body.String())
	}
	// Matching mtime + sha256 succeeds.
	okReq := `{"path":` + quote(scriptPath) + `,"content":"#!/bin/sh\necho v3\n","expected_mtime_ms":` + strconv.FormatInt(writeResp.MtimeMs, 10) + `,"expected_sha256":` + quote(writeResp.SHA256) + `}`
	okRes := call(t, handler, http.MethodPost, "/api/v1/system/write-file", strings.NewReader(okReq))
	if okRes.Code != http.StatusOK {
		t.Fatalf("matching optimistic write failed: %d %s", okRes.Code, okRes.Body.String())
	}

	// 6. Write body > 1 MiB (e.g. 1.5 MiB) succeeds under maxWriteJSONBody (16 MiB).
	bigContent := strings.Repeat("a", 1500*1024)
	bigReq, _ := json.Marshal(map[string]any{"path": filepath.Join(root, "big.log"), "content": bigContent})
	bigRes := call(t, handler, http.MethodPost, "/api/v1/system/write-file", strings.NewReader(string(bigReq)))
	if bigRes.Code != http.StatusOK {
		t.Fatalf("1.5 MiB write failed: %d %s", bigRes.Code, bigRes.Body.String())
	}
}

func testHandler(root string, store fakeStore, publisher Publisher, opener FileOpener) http.Handler {
	resolver := targetfs.NewResolver(targetfs.ResolverOptions{Store: store, DefaultWorkspace: root, AllowedRoots: []string{root}, LocalStageRoots: []string{root}})
	return NewHandler(Options{Authorizer: allowBrowser{}, Resolver: resolver, Publisher: publisher, Opener: opener, StagingRoot: filepath.Join(root, "stage")})
}

func call(t *testing.T, handler http.Handler, method, target string, body io.Reader) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, target, body)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func quote(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func queryEscape(value string) string {
	replacer := strings.NewReplacer("%", "%25", " ", "%20", "\\", "%5C", "目录", "%E7%9B%AE%E5%BD%95")
	return replacer.Replace(value)
}

var _ = errors.Is
