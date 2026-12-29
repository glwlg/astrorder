package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientFilesExtraEndpoints(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/files/tree":
			if r.URL.Query().Get("hide_hidden") != "1" || r.URL.Query().Get("reveal_path") != "/ws/src/main.go" || r.URL.Query().Get("depth") != "6" {
				t.Errorf("unexpected tree query: %s", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(FileTree{
				Root: "/ws",
				Items: []FileTreeEntry{
					{Name: "README.md", Path: "/ws/README.md", Size: 42},
				},
			})

		case "/api/v1/files/rename":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode rename body: %v", err)
			}
			if body["path"] != "/ws/old.txt" || body["name"] != "new.txt" || body["session_id"] != "sess-1" {
				t.Errorf("unexpected rename payload: %+v", body)
			}
			_ = json.NewEncoder(w).Encode(RenameFileResult{
				OK:   true,
				Path: "/ws/new.txt",
				Name: "new.txt",
			})

		case "/api/v1/files/delete":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode delete body: %v", err)
			}
			if body["path"] != "/ws/obsolete.txt" || body["session_id"] != "sess-1" {
				t.Errorf("unexpected delete payload: %+v", body)
			}
			_ = json.NewEncoder(w).Encode(DeleteFileResult{
				OK:   true,
				Path: "/ws/obsolete.txt",
			})

		case "/api/v1/files/upload":
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data;") {
				t.Errorf("expected multipart content-type, got %q", r.Header.Get("Content-Type"))
			}
			if err := r.ParseMultipartForm(4 << 20); err != nil {
				t.Errorf("ParseMultipartForm: %v", err)
			}
			if r.FormValue("parent") != "/ws/docs" || r.FormValue("session_id") != "sess-1" || r.FormValue("overwrite") != "true" {
				t.Errorf("unexpected multipart fields: parent=%q sid=%q overwrite=%q",
					r.FormValue("parent"), r.FormValue("session_id"), r.FormValue("overwrite"))
			}
			f, hdr, err := r.FormFile("file")
			if err != nil {
				t.Errorf("FormFile: %v", err)
				return
			}
			defer f.Close()
			raw, _ := io.ReadAll(f)
			if hdr.Filename != "spec.md" || string(raw) != "# Spec\n" {
				t.Errorf("unexpected uploaded file: name=%q data=%q", hdr.Filename, string(raw))
			}
			_ = json.NewEncoder(w).Encode(UploadWorkspaceFileResult{
				OK:   true,
				Path: "/ws/docs/spec.md",
				Name: "spec.md",
				Size: int64(len(raw)),
			})

		case "/api/v1/files/stage":
			var body struct {
				Paths           []string `json:"paths"`
				SessionID       string   `json:"session_id"`
				CopyToClipboard bool     `json:"copy_to_clipboard"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode stage body: %v", err)
			}
			if len(body.Paths) != 1 || body.Paths[0] != "/ws/spec.md" || !body.CopyToClipboard {
				t.Errorf("unexpected stage payload: %+v", body)
			}
			_ = json.NewEncoder(w).Encode(StageFilesResult{
				OK:           true,
				LocalPaths:   []string{"/ws/spec.md"},
				ClipboardSet: true,
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewClientWithHTTP(srv.URL, "tok", srv.Client())
	ctx := context.Background()

	tree, err := client.GetFileTreeWithOptions(ctx, FileTreeOptions{
		Path:       "/ws",
		SessionID:  "sess-1",
		Depth:      6,
		HideHidden: true,
		RevealPath: "/ws/src/main.go",
	})
	if err != nil || tree.Root != "/ws" || len(tree.Items) != 1 {
		t.Fatalf("GetFileTreeWithOptions: tree=%+v err=%v", tree, err)
	}

	ren, err := client.RenameFile(ctx, "/ws/old.txt", "new.txt", "sess-1", "")
	if err != nil || !ren.OK || ren.Path != "/ws/new.txt" || ren.Name != "new.txt" {
		t.Fatalf("RenameFile: res=%+v err=%v", ren, err)
	}

	del, err := client.DeleteFile(ctx, "/ws/obsolete.txt", "sess-1", "")
	if err != nil || !del.OK || del.Path != "/ws/obsolete.txt" {
		t.Fatalf("DeleteFile: res=%+v err=%v", del, err)
	}

	up, err := client.UploadWorkspaceFile(ctx, "/ws/docs", "spec.md", []byte("# Spec\n"), "sess-1", "", true)
	if err != nil || !up.OK || up.Path != "/ws/docs/spec.md" || up.Size != 7 {
		t.Fatalf("UploadWorkspaceFile: res=%+v err=%v", up, err)
	}

	if _, err := client.UploadWorkspaceFile(ctx, "/ws/docs", "", []byte("x"), "sess-1", "", false); err == nil {
		t.Fatal("expected error for empty upload file name")
	}

	stg, err := client.StageFiles(ctx, []string{"/ws/spec.md"}, "sess-1", "", true)
	if err != nil || !stg.OK || !stg.ClipboardSet || len(stg.LocalPaths) != 1 {
		t.Fatalf("StageFiles: res=%+v err=%v", stg, err)
	}
}
