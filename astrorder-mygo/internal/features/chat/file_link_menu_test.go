package chat

import (
	"encoding/json"
	"errors"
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

func waitForToastContaining(t *testing.T, st *state.Store, substr string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var matched bool
		st.Read(func(s *state.State) {
			for _, toast := range s.Toasts {
				if strings.Contains(toast.Message, substr) {
					matched = true
					return
				}
			}
		})
		if matched {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	var msgs []string
	st.Read(func(s *state.State) {
		for _, toast := range s.Toasts {
			msgs = append(msgs, toast.Message)
		}
	})
	t.Fatalf("timed out waiting for toast containing %q; got %v", substr, msgs)
}

func TestCopyFileLinkStagesAndWritesOSFileClipboard(t *testing.T) {
	var mu sync.Mutex
	var stageCopyFlags []bool
	var clipboardPaths []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/files/stage" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body struct {
			Paths           []string `json:"paths"`
			SessionID       string   `json:"session_id"`
			ConnectionID    string   `json:"connection_id"`
			CopyToClipboard bool     `json:"copy_to_clipboard"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		stageCopyFlags = append(stageCopyFlags, body.CopyToClipboard)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(api.StageFilesResult{
			OK:           true,
			LocalPaths:   []string{`C:\Users\luwei\AppData\Local\Astrorder\staged\Astrorder-Setup-0.2.2.exe`},
			ClipboardSet: body.CopyToClipboard,
		})
	}))
	defer srv.Close()

	origWriteFiles := writeClipboardFilesFunc
	t.Cleanup(func() { writeClipboardFilesFunc = origWriteFiles })
	writeClipboardFilesFunc = func(paths ...string) error {
		mu.Lock()
		clipboardPaths = append([]string(nil), paths...)
		mu.Unlock()
		return nil
	}

	st, _ := makeSeededStore()
	client := api.NewClient(api.Config{BaseURL: srv.URL})
	v := New(st, client, Callbacks{})
	snap := v.snapshot()

	v.copyFileLinkToClipboard(snap, "/home/luwei/workspace/glwlg/astrorder/release/Astrorder-Setup-0.2.2.exe")
	waitForToastContaining(t, st, "已复制 Astrorder-Setup-0.2.2.exe 到剪贴板")

	mu.Lock()
	defer mu.Unlock()
	if len(stageCopyFlags) != 1 || stageCopyFlags[0] != false {
		t.Fatalf("expected single StageFiles(copy_to_clipboard=false) call, got %v", stageCopyFlags)
	}
	if len(clipboardPaths) != 1 || !strings.HasSuffix(clipboardPaths[0], "Astrorder-Setup-0.2.2.exe") {
		t.Fatalf("expected desktop clipboard WriteFiles path, got %v", clipboardPaths)
	}
}

func TestCopyFileLinkFallsBackToServerClipboardWhenLocalWriteFails(t *testing.T) {
	var mu sync.Mutex
	var stageCopyFlags []bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			CopyToClipboard bool `json:"copy_to_clipboard"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		stageCopyFlags = append(stageCopyFlags, body.CopyToClipboard)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(api.StageFilesResult{
			OK:           true,
			LocalPaths:   []string{`C:\staged\demo.exe`},
			ClipboardSet: body.CopyToClipboard,
		})
	}))
	defer srv.Close()

	origWriteFiles := writeClipboardFilesFunc
	t.Cleanup(func() { writeClipboardFilesFunc = origWriteFiles })
	writeClipboardFilesFunc = func(_ ...string) error {
		return errors.New("clipboard unsupported in headless/wasm")
	}

	st, _ := makeSeededStore()
	client := api.NewClient(api.Config{BaseURL: srv.URL})
	v := New(st, client, Callbacks{})
	snap := v.snapshot()

	v.copyFileLinkToClipboard(snap, "/tmp/demo.exe")
	waitForToastContaining(t, st, "已复制 demo.exe 到剪贴板")

	mu.Lock()
	defer mu.Unlock()
	if len(stageCopyFlags) != 2 || stageCopyFlags[0] != false || stageCopyFlags[1] != true {
		t.Fatalf("expected fallback sequence [false, true], got %v", stageCopyFlags)
	}
}

func TestOpenFileLinkUsesSystemOpenFileAPIAndReveal(t *testing.T) {
	var mu sync.Mutex
	var actions []string
	var paths []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/system/open-file" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body struct {
			Path   string `json:"path"`
			Action string `json:"action"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		actions = append(actions, body.Action)
		paths = append(paths, body.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(api.OpenSystemFileResponse{Status: "ok", Opened: body.Path})
	}))
	defer srv.Close()

	st, _ := makeSeededStore()
	client := api.NewClient(api.Config{BaseURL: srv.URL})
	v := New(st, client, Callbacks{})
	snap := v.snapshot()

	v.openFileLinkWithSystemApp(snap, "/home/luwei/release/Astrorder-Setup-0.2.2.exe", "reveal")

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(actions)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(actions) != 1 || actions[0] != "reveal" || paths[0] != "/home/luwei/release/Astrorder-Setup-0.2.2.exe" {
		t.Fatalf("expected reveal request, got actions=%v paths=%v", actions, paths)
	}
}

func TestDownloadFileLinkStreamsStagedFileToDestination(t *testing.T) {
	dir := t.TempDir()
	srcFile := filepath.Join(dir, "Astrorder-Setup-0.2.2.exe")
	dstFile := filepath.Join(dir, "saved.exe")
	if err := os.WriteFile(srcFile, []byte("MZ-installer-payload"), 0o644); err != nil {
		t.Fatal(err)
	}

	origSave := saveFileLinkDialogFunc
	t.Cleanup(func() { saveFileLinkDialogFunc = origSave })
	saveFileLinkDialogFunc = func(_, _, stagedPath string, _ []byte) (bool, string, error) {
		if stagedPath != srcFile {
			return false, "", errors.New("unexpected stagedPath: " + stagedPath)
		}
		if err := copyLocalFileStreaming(stagedPath, dstFile); err != nil {
			return false, "", err
		}
		return true, dstFile, nil
	}

	st, _ := makeSeededStore()
	v := New(st, nil, Callbacks{})
	snap := v.snapshot()

	v.downloadFileLink(snap, srcFile)
	waitForToastContaining(t, st, "已保存到：saved.exe")

	got, err := os.ReadFile(dstFile)
	if err != nil || string(got) != "MZ-installer-payload" {
		t.Fatalf("saved file mismatch: %q err=%v", string(got), err)
	}
}
