package targetfs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestLocalFileSystemPreservesNamesBinaryAndTreeContract(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "工作 space")
	if err := os.MkdirAll(filepath.Join(workspace, "目录"), 0o755); err != nil {
		t.Fatal(err)
	}
	fsys, err := NewLocal(LocalOptions{Workspace: workspace, AllowedRoots: []string{root}})
	if err != nil {
		t.Fatal(err)
	}

	binary := []byte{0, 1, 2, 0xff, '\n'}
	written, err := fsys.WriteAtomic(context.Background(), filepath.Join(workspace, "目录", "季度 周报.bin"), bytes.NewReader(binary), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if written.Name != "季度 周报.bin" || written.Size != int64(len(binary)) {
		t.Fatalf("unexpected write result: %+v", written)
	}
	if err := os.WriteFile(filepath.Join(workspace, "z.txt"), []byte("z"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(workspace, "A-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(workspace, "dist"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(workspace, "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}

	read, err := fsys.Read(context.Background(), filepath.Join(workspace, "目录", "季度 周报.bin"))
	if err != nil {
		t.Fatal(err)
	}
	defer read.Reader.Close()
	got, err := io.ReadAll(read.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, binary) {
		t.Fatalf("binary changed: %v", got)
	}

	tree, err := fsys.List(context.Background(), ListRequest{Path: workspace, Depth: 1})
	if err != nil {
		t.Fatal(err)
	}
	gotNames := make([]string, len(tree.Items))
	for i := range tree.Items {
		gotNames[i] = tree.Items[i].Name
	}
	if want := []string{"A-dir", "dist", "目录", "z.txt"}; !reflect.DeepEqual(gotNames, want) {
		t.Fatalf("tree order=%q want=%q", gotNames, want)
	}

	search, err := fsys.Search(context.Background(), SearchRequest{Root: workspace, Query: "周报", Limit: 30})
	if err != nil {
		t.Fatal(err)
	}
	if len(search.Items) != 1 || search.Items[0].Name != "季度 周报.bin" || search.Items[0].RelativePath != "目录/季度 周报.bin" {
		t.Fatalf("unexpected search: %+v", search)
	}
}

func TestLocalFileSystemScopeRejectsTraversalAndEscapingSymlink(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "allowed")
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	fsys, err := NewLocal(LocalOptions{Workspace: root, AllowedRoots: []string{root}})
	if err != nil {
		t.Fatal(err)
	}

	for _, candidate := range []string{filepath.Join(root, "..", "outside", "secret.txt"), secret} {
		_, err := fsys.Read(context.Background(), candidate)
		assertStatus(t, err, 403)
	}

	link := filepath.Join(root, "escape")
	if err := os.Symlink(outside, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink unavailable: %v", err)
		}
		t.Fatal(err)
	}
	_, err = fsys.Read(context.Background(), filepath.Join(link, "secret.txt"))
	assertStatus(t, err, 403)
	_, err = fsys.WriteAtomic(context.Background(), filepath.Join(link, "new.txt"), strings.NewReader("no"), 0o600)
	assertStatus(t, err, 403)
}

func TestListClampsDepthAndRevealOnlyExtendsTargetBranch(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "a", "b", "c", "target.txt")
	other := filepath.Join(root, "x", "y", "z", "other.txt")
	for _, name := range []string{target, other} {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fsys, err := NewLocal(LocalOptions{Workspace: root, AllowedRoots: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	tree, err := fsys.List(context.Background(), ListRequest{Path: root, Depth: -100, RevealPath: target})
	if err != nil {
		t.Fatal(err)
	}
	if !treeContains(tree.Items, target) {
		t.Fatalf("reveal target missing: %+v", tree)
	}
	if treeContains(tree.Items, other) {
		t.Fatalf("depth clamp traversed unrelated branch: %+v", tree)
	}
}

func TestWriteAtomicHonorsCancellationWithoutPublishingPartialFile(t *testing.T) {
	root := t.TempDir()
	fsys, err := NewLocal(LocalOptions{Workspace: root, AllowedRoots: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	target := filepath.Join(root, "cancelled.txt")
	_, err = fsys.WriteAtomic(ctx, target, strings.NewReader("must not appear"), 0o600)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error=%v want context canceled", err)
	}
	if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
		t.Fatalf("partial target exists: %v", statErr)
	}
}

func TestSSHAndWSLCommandsAreFixedAndPreserveConnectionConfiguration(t *testing.T) {
	ssh, err := BuildSSHCommand(SSHConfig{
		Binary: "ssh-custom", Host: "ignored.example", Alias: "prod-alias", Port: 2222,
		User: "operator", IdentityFile: `C:\Keys\id key`, HelperPath: "/opt/astrorder/v1/astrorder-helper",
	})
	if err != nil {
		t.Fatal(err)
	}
	wantSSH := []string{
		"ssh-custom", "-o", "BatchMode=yes", "-p", "2222", "-l", "operator", "-i", `C:\Keys\id key`,
		"--", "prod-alias", "exec '/opt/astrorder/v1/astrorder-helper' '--stdio' '--protocol' '1'",
	}
	if !reflect.DeepEqual(ssh, wantSSH) {
		t.Fatalf("ssh argv=%q want=%q", ssh, wantSSH)
	}
	joined := strings.Join(ssh, " ")
	if strings.Contains(joined, "StrictHostKeyChecking") || strings.Contains(joined, "UserKnownHostsFile") {
		t.Fatalf("host-key defaults were overridden: %q", ssh)
	}

	wsl, err := BuildWSLCommand(WSLConfig{Binary: "wsl.exe", Distro: "Ubuntu-24.04", HelperPath: "/usr/local/lib/astrorder/v1/astrorder-helper"})
	if err != nil {
		t.Fatal(err)
	}
	wantWSL := []string{"wsl.exe", "-d", "Ubuntu-24.04", "--exec", "/usr/local/lib/astrorder/v1/astrorder-helper", "--stdio", "--protocol", "1"}
	if !reflect.DeepEqual(wsl, wantWSL) {
		t.Fatalf("wsl argv=%q want=%q", wsl, wantWSL)
	}
}

func treeContains(items []Entry, path string) bool {
	for _, item := range items {
		if item.Path == path {
			return true
		}
		if item.Children != nil && treeContains(*item.Children, path) {
			return true
		}
	}
	return false
}

func assertStatus(t *testing.T, err error, status int) {
	t.Helper()
	var target *Error
	if !errors.As(err, &target) || target.Status != status {
		t.Fatalf("error=%T %v want status %d", err, err, status)
	}
}

func TestListKeepsWorkingWithBrokenAndEscapingSymlinks(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "work")
	outside := filepath.Join(base, "outside")
	for _, dir := range []string{filepath.Join(root, "real", "sub"), outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "real", "sub", "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "missing"), filepath.Join(root, "broken")); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink unavailable: %v", err)
		}
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	fsys, err := NewLocal(LocalOptions{Workspace: root, AllowedRoots: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	tree, err := fsys.List(context.Background(), ListRequest{Path: root, Depth: 6})
	if err != nil {
		t.Fatalf("one odd entry must not fail the whole tree: %v", err)
	}
	names := map[string]Entry{}
	for _, item := range tree.Items {
		names[item.Name] = item
	}
	for _, name := range []string{"broken", "escape", "real"} {
		if _, ok := names[name]; !ok {
			t.Fatalf("%s missing from %+v", name, tree.Items)
		}
	}
	if names["broken"].IsDir || names["broken"].Children != nil || names["escape"].IsDir || names["escape"].Children != nil {
		t.Fatalf("unresolvable and escaping links must be inert leaves: %+v %+v", names["broken"], names["escape"])
	}
	if !treeContains(tree.Items, filepath.Join(root, "real", "sub", "a.txt")) {
		t.Fatalf("regular entries still listed: %+v", tree.Items)
	}
}

func TestListBoundsHugeTreesAndLeavesDeepDirectoriesForOnDemandLoading(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 40; i++ {
		dir := filepath.Join(root, fmt.Sprintf("d%02d", i))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for j := 0; j < 100; j++ {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%03d.txt", j)), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	fsys, err := NewLocal(LocalOptions{Workspace: root, AllowedRoots: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	tree, err := fsys.List(context.Background(), ListRequest{Path: root, Depth: 6})
	if err != nil {
		t.Fatal(err)
	}
	if !tree.Truncated {
		t.Fatal("4000 entries must be reported as truncated")
	}
	total, unexpanded := 0, 0
	for _, item := range tree.Items {
		total++
		if item.Children == nil {
			unexpanded++
			continue
		}
		total += len(*item.Children)
	}
	if total > maxTreeEntries+100 || unexpanded == 0 || unexpanded == len(tree.Items) {
		t.Fatalf("total=%d unexpanded=%d of %d", total, unexpanded, len(tree.Items))
	}
	// Asking for an unexpanded directory directly returns its content.
	sub, err := fsys.List(context.Background(), ListRequest{Path: filepath.Join(root, "d39"), Depth: 1})
	if err != nil || len(sub.Items) != 100 || sub.Truncated {
		t.Fatalf("%d %v %v", len(sub.Items), sub.Truncated, err)
	}
}

func TestListRevealPathIsAlwaysExpandedEvenWhenTruncated(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 40; i++ {
		dir := filepath.Join(root, fmt.Sprintf("d%02d", i))
		if err := os.MkdirAll(filepath.Join(dir, "deep"), 0o755); err != nil {
			t.Fatal(err)
		}
		for j := 0; j < 100; j++ {
			os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%03d.txt", j)), nil, 0o600)
		}
	}
	target := filepath.Join(root, "d39", "deep", "want.txt")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	fsys, err := NewLocal(LocalOptions{Workspace: root, AllowedRoots: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	tree, err := fsys.List(context.Background(), ListRequest{Path: root, Depth: 1, RevealPath: target})
	if err != nil {
		t.Fatal(err)
	}
	if !treeContains(tree.Items, target) {
		t.Fatal("reveal target must be present")
	}
}

func TestCleanPathPreservesPOSIXRootAndNormalizesWindowsDriveFileURIs(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{
			input: "file:///home/luwei/workspace/OpsCore/docs/designs/security-drill/03-drill-arena.png",
			want:  "/home/luwei/workspace/OpsCore/docs/designs/security-drill/03-drill-arena.png",
		},
		{
			input: "file://localhost/home/luwei/docs/a.png",
			want:  "/home/luwei/docs/a.png",
		},
		{
			input: "file:///C:/Users/fixture/output/chart.png",
			want:  "C:/Users/fixture/output/chart.png",
		},
		{
			input: "file://localhost/C:/Users/fixture/output/chart.png",
			want:  "C:/Users/fixture/output/chart.png",
		},
		{
			input: "FILE:///c:\\Users\\fixture\\chart.png",
			want:  "c:\\Users\\fixture\\chart.png",
		},
		{
			input: "file://C:/Users/fixture/chart.png",
			want:  "C:/Users/fixture/chart.png",
		},
		{
			input: "  </home/luwei/a.png>  ",
			want:  "/home/luwei/a.png",
		},
	}
	for _, tc := range cases {
		if got := CleanPath(tc.input); got != tc.want {
			t.Errorf("CleanPath(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestReadRangeAndHelperProtocol(t *testing.T) {
	root := t.TempDir()
	videoPath := filepath.Join(root, "clip.mp4")
	content := []byte("0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ")
	if err := os.WriteFile(videoPath, content, 0o600); err != nil {
		t.Fatal(err)
	}

	fsys, err := NewLocal(LocalOptions{Workspace: root, AllowedRoots: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	rr, ok := fsys.(RangeReader)
	if !ok {
		t.Fatal("localFileSystem must implement RangeReader")
	}
	res, err := rr.ReadRange(context.Background(), videoPath, 10, 6)
	if err != nil {
		t.Fatalf("ReadRange failed: %v", err)
	}
	defer res.Reader.Close()
	got, err := io.ReadAll(res.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "ABCDEF" || res.Info.Size != int64(len(content)) || res.ContentType != "video/mp4" {
		t.Fatalf("got=%q size=%d ct=%q", string(got), res.Info.Size, res.ContentType)
	}

	// Verify helper stdio protocol read_range returns only the requested slice with full file size metadata.
	reqData, _ := json.Marshal(scopeRequest{
		Workspace:    root,
		AllowedRoots: []string{root},
		Request:      mustJSON(t, map[string]any{"path": videoPath, "offset": 2, "length": 5}),
	})
	headerBytes, _ := json.Marshal(Request{Version: ProtocolVersion, Action: "read_range", Data: reqData})
	var out bytes.Buffer
	if err := ServeHelper(context.Background(), bytes.NewReader(append(headerBytes, '\n')), &out); err != nil {
		t.Fatalf("ServeHelper read_range failed: %v", err)
	}
	idx := bytes.IndexByte(out.Bytes(), '\n')
	if idx < 0 {
		t.Fatalf("missing response header newline: %q", out.String())
	}
	var resp Response
	if err := json.Unmarshal(out.Bytes()[:idx], &resp); err != nil || !resp.OK || resp.PayloadSize != 5 {
		t.Fatalf("unexpected helper response: %+v err=%v", resp, err)
	}
	if body := string(out.Bytes()[idx+1:]); body != "23456" {
		t.Fatalf("helper read_range payload=%q, want 23456", body)
	}
}

func TestJoinPathUsesPOSIXForRemoteAndSlashWorkspaces(t *testing.T) {
	if got := JoinPath(Resolved{Kind: "ssh", Workspace: "/home/dev/repo"}, "/home/dev/repo", `sub\file.txt`); got != "/home/dev/repo/sub/file.txt" {
		t.Fatalf("ssh JoinPath=%q", got)
	}
	if got := JoinPath(Resolved{Kind: "wsl", Workspace: "/home/dev/repo"}, "/home/dev/repo", "a", "b.txt"); got != "/home/dev/repo/a/b.txt" {
		t.Fatalf("wsl JoinPath=%q", got)
	}
	if got := JoinPath(Resolved{Kind: "local", Workspace: "/tmp/ws"}, "/tmp/ws", `dir\a.txt`); got != "/tmp/ws/dir/a.txt" {
		t.Fatalf("posix local JoinPath=%q", got)
	}
}

func TestLocalRenameAndDeleteSupportDirectoriesSymlinksAndProtectRoots(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "ws")
	outside := filepath.Join(base, "outside")
	for _, dir := range []string{filepath.Join(root, "folder", "nested"), filepath.Join(root, "keep-target"), outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "folder", "nested", "a.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "keep-target", "safe.txt"), []byte("safe"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "ext.txt"), []byte("ext"), 0o600); err != nil {
		t.Fatal(err)
	}

	fsys, err := NewLocal(LocalOptions{Workspace: root, AllowedRoots: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	local := fsys.(*localFileSystem)
	ctx := context.Background()

	// Rename directory preserves nested contents.
	renamed, err := local.Rename(ctx, RenameRequest{Path: filepath.Join(root, "folder"), Name: "folder-renamed"})
	if err != nil || !renamed.IsDir || renamed.Name != "folder-renamed" {
		t.Fatalf("rename dir: info=%+v err=%v", renamed, err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "folder-renamed", "nested", "a.txt")); err != nil || string(data) != "hello" {
		t.Fatalf("nested file lost after dir rename: %q %v", data, err)
	}

	// Protecting workspace root on rename and delete returns 400.
	_, err = local.Rename(ctx, RenameRequest{Path: root, Name: "evil"})
	assertStatus(t, err, 400)
	err = local.Delete(ctx, DeleteRequest{Path: root})
	assertStatus(t, err, 400)
	err = local.Delete(ctx, DeleteRequest{Path: filepath.Join(outside, "ext.txt")})
	assertStatus(t, err, 403)

	// Delete non-empty directory succeeds via RemoveAll.
	if err := local.Delete(ctx, DeleteRequest{Path: filepath.Join(root, "folder-renamed")}); err != nil {
		t.Fatalf("delete dir failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "folder-renamed")); !os.IsNotExist(err) {
		t.Fatalf("deleted dir still exists: %v", err)
	}

	// Deleting a symlink to a directory removes only the symlink, preserving the target directory.
	if runtime.GOOS != "windows" {
		linkDir := filepath.Join(root, "link-to-keep")
		if err := os.Symlink(filepath.Join(root, "keep-target"), linkDir); err != nil {
			t.Fatal(err)
		}
		if err := local.Delete(ctx, DeleteRequest{Path: linkDir}); err != nil {
			t.Fatalf("delete symlink failed: %v", err)
		}
		if _, err := os.Lstat(linkDir); !os.IsNotExist(err) {
			t.Fatalf("symlink remained: %v", err)
		}
		if data, err := os.ReadFile(filepath.Join(root, "keep-target", "safe.txt")); err != nil || string(data) != "safe" {
			t.Fatalf("symlink delete damaged target: %q %v", data, err)
		}
		// Deleting a broken symlink also succeeds.
		broken := filepath.Join(root, "broken-link")
		if err := os.Symlink(filepath.Join(root, "does-not-exist"), broken); err != nil {
			t.Fatal(err)
		}
		if err := local.Delete(ctx, DeleteRequest{Path: broken}); err != nil {
			t.Fatalf("delete broken symlink failed: %v", err)
		}
	}
}

func TestListDepthCutoffLeavesChildrenNilForLazyLoading(t *testing.T) {
	root := t.TempDir()
	deepLeaf := filepath.Join(root, "l1", "l2", "l3", "l4", "l5", "l6", "l7", "leaf.txt")
	if err := os.MkdirAll(filepath.Dir(deepLeaf), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(deepLeaf, []byte("deep"), 0o600); err != nil {
		t.Fatal(err)
	}
	fsys, err := NewLocal(LocalOptions{Workspace: root, AllowedRoots: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	tree, err := fsys.List(context.Background(), ListRequest{Path: root, Depth: 6})
	if err != nil {
		t.Fatal(err)
	}
	if !tree.Truncated {
		t.Fatal("expected tree.Truncated=true when >6 levels deep")
	}
	cur := tree.Items
	for level := 1; level <= 6; level++ {
		if len(cur) != 1 || cur[0].Name != fmt.Sprintf("l%d", level) {
			t.Fatalf("level %d unexpected items: %+v", level, cur)
		}
		if level == 6 {
			if cur[0].Children != nil {
				t.Fatalf("depth-cutoff dir l6 must have Children == nil for lazy load, got %+v", *cur[0].Children)
			}
			break
		}
		if cur[0].Children == nil {
			t.Fatalf("level %d unexpectedly unexpanded", level)
		}
		cur = *cur[0].Children
	}
	// On-demand listing of l6 returns l7/leaf.txt.
	sub, err := fsys.List(context.Background(), ListRequest{Path: filepath.Join(root, "l1", "l2", "l3", "l4", "l5", "l6"), Depth: 6})
	if err != nil || !treeContains(sub.Items, deepLeaf) {
		t.Fatalf("lazy load l6 failed: %+v err=%v", sub, err)
	}
}

func TestSearchSkipsUnreadableAndEscapingLinksMatchesRelativePathAndHidden(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "ws")
	outside := filepath.Join(base, "outside")
	for _, dir := range []string{
		filepath.Join(root, "src", "sidecar"),
		filepath.Join(root, ".github", "workflows"),
		filepath.Join(root, ".git"),
		outside,
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for rel, body := range map[string]string{
		filepath.Join("src", "sidecar", "files.go"):       "package sidecar",
		filepath.Join(".github", "workflows", "ci.yml"):   "name: ci",
		".env.local":                                      "PORT=8080",
		filepath.Join(".git", "HEAD"):                     "ref: refs/heads/main",
	} {
		if err := os.WriteFile(filepath.Join(root, rel), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(outside, filepath.Join(root, "escape-dir")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "escape-file.txt")); err != nil {
			t.Fatal(err)
		}
		if os.Geteuid() != 0 {
			noAccess := filepath.Join(root, "noaccess")
			if err := os.Mkdir(noAccess, 0o000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(noAccess, 0o755) })
		}
	}

	fsys, err := NewLocal(LocalOptions{Workspace: root, AllowedRoots: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// Relative path matching works and escaping links / unreadable dirs do not abort search.
	res, err := fsys.Search(ctx, SearchRequest{Root: root, Query: "sidecar/files", Limit: 20})
	if err != nil {
		t.Fatalf("search failed on escaping link/unreadable dir: %v", err)
	}
	if len(res.Items) != 1 || res.Items[0].RelativePath != "src/sidecar/files.go" {
		t.Fatalf("relative path search=%+v", res.Items)
	}

	// Default search hides dot-files/dot-dirs.
	res, err = fsys.Search(ctx, SearchRequest{Root: root, Query: "ci.yml", Limit: 20})
	if err != nil || len(res.Items) != 0 {
		t.Fatalf("hidden file leaked without IncludeHidden: %+v err=%v", res.Items, err)
	}

	// Query starting with '.' matches hidden files/dirs while still skipping .git.
	res, err = fsys.Search(ctx, SearchRequest{Root: root, Query: ".env", Limit: 20})
	if err != nil || len(res.Items) != 1 || res.Items[0].Name != ".env.local" {
		t.Fatalf("dot-query search=%+v err=%v", res.Items, err)
	}
	res, err = fsys.Search(ctx, SearchRequest{Root: root, Query: ".git", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range res.Items {
		if strings.HasPrefix(item.RelativePath, ".git/") {
			t.Fatalf(".git entry must always be skipped: %+v", item)
		}
	}

	// IncludeHidden=true matches .github/workflows/ci.yml and still skips .git/HEAD.
	res, err = fsys.Search(ctx, SearchRequest{Root: root, Query: "ci.yml", Limit: 20, IncludeHidden: true})
	if err != nil || len(res.Items) != 1 || res.Items[0].RelativePath != ".github/workflows/ci.yml" {
		t.Fatalf("IncludeHidden search=%+v err=%v", res.Items, err)
	}
	res, err = fsys.Search(ctx, SearchRequest{Root: root, Query: "HEAD", Limit: 20, IncludeHidden: true})
	if err != nil || len(res.Items) != 0 {
		t.Fatalf(".git/HEAD leaked with IncludeHidden: %+v err=%v", res.Items, err)
	}
}

func TestExecGitStageUnstageUnbornHeadAndDiscard(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	ctx := context.Background()
	runCmd := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	// 1. Unborn HEAD repo: stage then unstage falls back to `git rm --cached`.
	unborn := t.TempDir()
	runCmd(unborn, "init", "-q")
	if err := os.WriteFile(filepath.Join(unborn, "first.txt"), []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fsys, err := NewLocal(LocalOptions{Workspace: unborn, AllowedRoots: []string{unborn}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := fsys.ExecGit(ctx, GitRequest{Operation: GitStage, Workspace: unborn, Paths: []string{"first.txt"}})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("unborn stage=%+v err=%v", res, err)
	}
	res, err = fsys.ExecGit(ctx, GitRequest{Operation: GitUnstage, Workspace: unborn, Paths: []string{"first.txt"}})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("unborn unstage=%+v err=%v", res, err)
	}
	statusRes, err := fsys.ExecGit(ctx, GitRequest{Operation: GitStatus, Workspace: unborn})
	if err != nil || !strings.Contains(string(statusRes.Stdout), "?? first.txt") {
		t.Fatalf("expected untracked after unborn unstage, got %q err=%v", string(statusRes.Stdout), err)
	}
	if _, err := os.Stat(filepath.Join(unborn, "first.txt")); err != nil {
		t.Fatalf("unborn unstage deleted working tree file: %v", err)
	}

	// 2. Committed repo: stage, unstage, discard, and traversal rejection.
	runCmd(unborn, "add", "first.txt")
	runCmd(unborn, "-c", "user.name=Test", "-c", "user.email=test@invalid", "commit", "-qm", "init")
	if err := os.WriteFile(filepath.Join(unborn, "first.txt"), []byte("modified\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err = fsys.ExecGit(ctx, GitRequest{Operation: GitStage, Workspace: unborn, All: true})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("stage all=%+v err=%v", res, err)
	}
	res, err = fsys.ExecGit(ctx, GitRequest{Operation: GitUnstage, Workspace: unborn, Paths: []string{"first.txt"}})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("unstage=%+v err=%v", res, err)
	}
	res, err = fsys.ExecGit(ctx, GitRequest{Operation: GitDiscard, Workspace: unborn, Paths: []string{"first.txt"}})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("discard=%+v err=%v", res, err)
	}
	if got, err := os.ReadFile(filepath.Join(unborn, "first.txt")); err != nil || string(got) != "one\n" {
		t.Fatalf("discard content=%q err=%v", got, err)
	}
	_, err = fsys.ExecGit(ctx, GitRequest{Operation: GitStage, Workspace: unborn, Paths: []string{"../escape.txt"}})
	assertStatus(t, err, 400)
}
