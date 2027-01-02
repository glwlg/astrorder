package targetfs

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRemoteFileSystemRunsVersionedHelperInSubprocess(t *testing.T) {
	root := t.TempDir()
	filesystem, err := NewRemote(RemoteOptions{
		Workspace: root, AllowedRoots: []string{root},
		Command:     []string{os.Args[0], "-test.run=TestRemoteHelperProcess", "--"},
		Environment: []string{"GO_WANT_F07_HELPER=1"},
		StageRoots:  []string{root},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "远程 binary.bin")
	payload := []byte{0, 1, 0xff, '\n'}
	info, err := filesystem.WriteAtomic(context.Background(), path, bytes.NewReader(payload), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size != int64(len(payload)) {
		t.Fatalf("write info=%+v", info)
	}
	read, err := filesystem.Read(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(read.Reader)
	closeErr := read.Reader.Close()
	if err != nil || closeErr != nil || !bytes.Equal(got, payload) {
		t.Fatalf("read=%v err=%v close=%v", got, err, closeErr)
	}
	list, err := filesystem.List(context.Background(), ListRequest{Path: root, Depth: 1})
	if err != nil || len(list.Items) != 1 || list.Items[0].Name != "远程 binary.bin" {
		t.Fatalf("list=%+v err=%v", list, err)
	}
}

func TestRemoteStageCanRepeatWithoutOverwritingPriorCopy(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "repeat.txt")
	if err := os.WriteFile(path, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	filesystem, err := NewRemote(RemoteOptions{Workspace: root, AllowedRoots: []string{root}, Command: []string{os.Args[0], "-test.run=TestRemoteHelperProcess", "--"}, Environment: []string{"GO_WANT_F07_HELPER=1", "GO_F07_EXPORT_DELAY=1"}, StageRoots: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(root, "staged")
	first, err := filesystem.Stage(context.Background(), StageRequest{Paths: []string{path}, Destination: destination})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("second"), 0600); err != nil {
		t.Fatal(err)
	}
	second, err := filesystem.Stage(context.Background(), StageRequest{Paths: []string{path}, Destination: destination})
	if err != nil {
		t.Fatal(err)
	}
	if first.Paths[0] == second.Paths[0] {
		t.Fatal("copies share a path")
	}
	for i, result := range []StageResult{first, second} {
		data, err := os.ReadFile(result.Paths[0])
		if err != nil || string(data) != []string{"first", "second"}[i] || filepath.Base(result.Paths[0]) != "repeat.txt" {
			t.Fatalf("copy %d: %q %v", i, data, err)
		}
	}
}

func TestRemoteFileSystemRenameAndDeleteFilesAndDirectories(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "remote-dir")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "note.txt"), []byte("remote"), 0o600); err != nil {
		t.Fatal(err)
	}
	filesystem, err := NewRemote(RemoteOptions{
		Workspace:   root,
		AllowedRoots: []string{root},
		Command:     []string{os.Args[0], "-test.run=TestRemoteHelperProcess", "--"},
		Environment: []string{"GO_WANT_F07_HELPER=1"},
		StageRoots:  []string{root},
	})
	if err != nil {
		t.Fatal(err)
	}
	remote := filesystem.(*remoteFileSystem)
	ctx := context.Background()

	renamed, err := remote.Rename(ctx, RenameRequest{Path: dir, Name: "remote-dir-v2"})
	if err != nil || !renamed.IsDir || renamed.Name != "remote-dir-v2" {
		t.Fatalf("remote rename dir=%+v err=%v", renamed, err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "remote-dir-v2", "sub", "note.txt")); err != nil || string(data) != "remote" {
		t.Fatalf("remote renamed content=%q err=%v", data, err)
	}
	if err := remote.Delete(ctx, DeleteRequest{Path: root}); err == nil {
		t.Fatal("remote delete of workspace root must fail")
	}
	if err := remote.Delete(ctx, DeleteRequest{Path: renamed.Path}); err != nil {
		t.Fatalf("remote delete dir failed: %v", err)
	}
	if _, err := os.Stat(renamed.Path); !os.IsNotExist(err) {
		t.Fatalf("remote deleted dir remains: %v", err)
	}
}

func TestRemoteHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_F07_HELPER") != "1" {
		return
	}
	if err := ServeHelper(context.Background(), os.Stdin, os.Stdout); err != nil {
		os.Exit(1)
	}
	if os.Getenv("GO_F07_EXPORT_DELAY") == "1" {
		time.Sleep(100 * time.Millisecond)
	}
	os.Exit(0)
}
