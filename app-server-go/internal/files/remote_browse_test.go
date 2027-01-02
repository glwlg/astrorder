package files

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/targetfs"
)

func init() {
	if os.Getenv("ASTRORDER_TEST_BROWSE_HELPER") != "1" {
		return
	}
	_ = targetfs.ServeHelper(context.Background(), os.Stdin, os.Stdout)
	os.Exit(0)
}

func TestRemoteProjectBrowserCanReturnToParent(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	child := filepath.Join(root, "child")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ASTRORDER_TEST_BROWSE_HELPER", "1")
	resolver := targetfs.NewResolver(targetfs.ResolverOptions{Store: fakeStore{connection: map[string]any{"settings": map[string]any{"host": "example.test"}}}, SSHBinary: executable, HelperPath: "fixture"})
	handler := NewHandler(Options{Authorizer: allowBrowser{}, Resolver: resolver})
	request := httptest.NewRequest(http.MethodGet, "/api/v1/files/tree?depth=1&connection_id=remote&path="+queryEscape(child), nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != 200 {
		t.Fatalf("tree=%d %s", response.Code, response.Body.String())
	}
	var result targetfs.ListResult
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Parent == nil || *result.Parent != root {
		t.Fatalf("parent=%v, want %s", result.Parent, root)
	}
}

func TestRemoteProjectBrowserDefaultsToHomeHidesHiddenAndSupportsTilde(t *testing.T) {
	root := t.TempDir()
	fakeHome := filepath.Join(root, "home", "alice")
	if err := os.MkdirAll(filepath.Join(fakeHome, "workspace"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(fakeHome, ".config", "app"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(fakeHome, "lost+found"), 0o700); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ASTRORDER_TEST_BROWSE_HELPER", "1")
	helperPath := filepath.ToSlash(filepath.Join(fakeHome, ".local", "lib", "astrorder", "helper", "deadbeef", "astrorder-helper"))
	resolver := targetfs.NewResolver(targetfs.ResolverOptions{
		Store: fakeStore{connection: map[string]any{
			"settings": map[string]any{
				"host": "example.test",
				"user": "alice",
			},
		}},
		SSHBinary:  executable,
		HelperPath: helperPath,
	})
	handler := NewHandler(Options{Authorizer: allowBrowser{}, Resolver: resolver})

	// 1. default_home=1 & hide_hidden=1 opens fakeHome and hides .config & lost+found.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/files/tree?depth=1&connection_id=remote&default_home=1&hide_hidden=1", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("default_home tree=%d %s", rec.Code, rec.Body.String())
	}
	var res targetfs.ListResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if filepath.Clean(res.Root) != filepath.Clean(fakeHome) {
		t.Fatalf("root=%q, want %q", res.Root, fakeHome)
	}
	if len(res.Items) != 1 || res.Items[0].Name != "workspace" {
		t.Fatalf("items=%+v, want only [workspace]", res.Items)
	}

	// 2. Manual path with ~/... into a hidden directory (~/.config) resolves cleanly.
	reqHidden := httptest.NewRequest(http.MethodGet, "/api/v1/files/tree?depth=1&connection_id=remote&hide_hidden=1&path="+queryEscape("~/.config"), nil)
	recHidden := httptest.NewRecorder()
	handler.ServeHTTP(recHidden, reqHidden)
	if recHidden.Code != http.StatusOK {
		t.Fatalf("tilde hidden tree=%d %s", recHidden.Code, recHidden.Body.String())
	}
	var hiddenRes targetfs.ListResult
	if err := json.Unmarshal(recHidden.Body.Bytes(), &hiddenRes); err != nil {
		t.Fatal(err)
	}
	if filepath.Clean(hiddenRes.Root) != filepath.Clean(filepath.Join(fakeHome, ".config")) || len(hiddenRes.Items) != 1 || hiddenRes.Items[0].Name != "app" {
		t.Fatalf("unexpected tilde hidden listing: %+v", hiddenRes)
	}
}

func TestRemoteFileRenameAndDeleteHTTPViaHelper(t *testing.T) {
	root := t.TempDir()
	subDir := filepath.Join(root, "remote-folder")
	if err := os.MkdirAll(subDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "item.txt"), []byte("payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ASTRORDER_TEST_BROWSE_HELPER", "1")
	resolver := targetfs.NewResolver(targetfs.ResolverOptions{
		Store: fakeStore{connection: map[string]any{
			"settings": map[string]any{
				"host":      "example.test",
				"workspace": root,
			},
		}},
		SSHBinary:  executable,
		HelperPath: "fixture",
	})
	handler := NewHandler(Options{Authorizer: allowBrowser{}, Resolver: resolver})

	renameRes := call(t, handler, http.MethodPost, "/api/v1/files/rename",
		strings.NewReader(`{"path":`+quote(subDir)+`,"name":"remote-renamed","connection_id":"remote"}`))
	if renameRes.Code != http.StatusOK {
		t.Fatalf("remote rename=%d %s", renameRes.Code, renameRes.Body.String())
	}
	renamedDir := filepath.Join(root, "remote-renamed")
	if data, err := os.ReadFile(filepath.Join(renamedDir, "item.txt")); err != nil || string(data) != "payload" {
		t.Fatalf("remote renamed dir content=%q err=%v", data, err)
	}

	delRes := call(t, handler, http.MethodPost, "/api/v1/files/delete",
		strings.NewReader(`{"path":`+quote(renamedDir)+`,"connection_id":"remote"}`))
	if delRes.Code != http.StatusOK {
		t.Fatalf("remote delete=%d %s", delRes.Code, delRes.Body.String())
	}
	if _, err := os.Stat(renamedDir); !os.IsNotExist(err) {
		t.Fatalf("remote deleted dir remains: %v", err)
	}
}
