package chat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func makeTinyBMP() []byte {
	// Minimal 1x1 24-bit uncompressed BMP (58 bytes).
	return []byte{
		'B', 'M', 58, 0, 0, 0, 0, 0, 0, 0, 54, 0, 0, 0,
		40, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 1, 0, 24, 0,
		0, 0, 0, 0, 4, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
		0, 0, 0, 0, 0, 0, 0, 0,
		0x22, 0x66, 0xee, 0x00,
	}
}

func TestComposerDropHandleDroppedFilesMixedAndDedup(t *testing.T) {
	ui.TakeTurn(t)
	st, _ := makeSeededStore()
	v := New(st, nil, Callbacks{})

	dir := t.TempDir()
	pngPath := filepath.Join(dir, "diagram.png")
	goPath := filepath.Join(dir, "handler.go")
	bmpPath := filepath.Join(dir, "icon.bmp")
	subDir := filepath.Join(dir, "nested-folder")
	dupNameDir := filepath.Join(dir, "other")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir subdir: %v", err)
	}
	if err := os.MkdirAll(dupNameDir, 0o755); err != nil {
		t.Fatalf("mkdir dupNameDir: %v", err)
	}
	dupNamePath := filepath.Join(dupNameDir, "handler.go")

	if err := os.WriteFile(pngPath, makeTinyPNG(t), 0o600); err != nil {
		t.Fatalf("write png: %v", err)
	}
	if err := os.WriteFile(goPath, []byte("package main\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatalf("write go: %v", err)
	}
	if err := os.WriteFile(bmpPath, makeTinyBMP(), 0o600); err != nil {
		t.Fatalf("write bmp: %v", err)
	}
	if err := os.WriteFile(dupNamePath, []byte("package other\n"), 0o600); err != nil {
		t.Fatalf("write dup go: %v", err)
	}

	// Drop PNG + Go + BMP + directory + exact duplicate path + same-name duplicate path
	added := v.HandleDroppedFiles([]string{pngPath, goPath, bmpPath, subDir, pngPath, dupNamePath})
	if added != 3 {
		t.Fatalf("expected 3 staged files (PNG + Go + BMP, skipping dir & duplicates), got %d", added)
	}

	var atts []state.ComposerAttachment
	var toasts []state.Toast
	st.Read(func(s *state.State) {
		atts = append([]state.ComposerAttachment(nil), s.Composer.Attachments...)
		toasts = append([]state.Toast(nil), s.Toasts...)
	})
	if len(atts) != 3 {
		t.Fatalf("expected 3 composer attachments, got %d", len(atts))
	}
	if atts[0].Attachment.Name != "diagram.png" || atts[0].Attachment.MediaType != "image/png" {
		t.Fatalf("unexpected png attachment: %+v", atts[0].Attachment)
	}
	if atts[1].Attachment.Name != "handler.go" || !strings.HasPrefix(atts[1].Attachment.MediaType, "text/") {
		t.Fatalf("unexpected go attachment: %+v", atts[1].Attachment)
	}
	if atts[2].Attachment.Name != "icon.bmp" || atts[2].Attachment.MediaType != "image/bmp" {
		t.Fatalf("unexpected bmp attachment: %+v", atts[2].Attachment)
	}
	if !v.pendingComposerFocus.Load() {
		t.Fatal("expected pendingComposerFocus=true after HandleDroppedFiles")
	}

	foundSuccessToast := false
	for _, ts := range toasts {
		if ts.Kind == state.ToastSuccess && strings.Contains(ts.Message, "已添加 3 个拖放文件") {
			foundSuccessToast = true
			break
		}
	}
	if !foundSuccessToast {
		t.Fatalf("expected success toast '已添加 3 个拖放文件', got toasts=%+v", toasts)
	}

	// Re-dropping already staged file deduplicates cleanly without duplicating attachments
	addedAgain := v.HandleDroppedFiles([]string{pngPath})
	if addedAgain != 0 {
		t.Fatalf("expected 0 when re-dropping already staged file, got %d", addedAgain)
	}
	st.Read(func(s *state.State) {
		atts = append([]state.ComposerAttachment(nil), s.Composer.Attachments...)
	})
	if len(atts) != 3 {
		t.Fatalf("expected attachment count unchanged at 3, got %d", len(atts))
	}

	// Verify file:// URI path normalization stages a new document cleanly
	mdPath := filepath.Join(dir, "design doc.md")
	if err := os.WriteFile(mdPath, []byte("# Braun Spec\n"), 0o600); err != nil {
		t.Fatalf("write md: %v", err)
	}
	fileURI := "file://" + strings.ReplaceAll(filepath.ToSlash(mdPath), " ", "%20")
	if got := v.HandleDroppedFiles([]string{fileURI}); got != 1 {
		t.Fatalf("expected file:// URI to stage 1 file, got %d", got)
	}
}

func TestComposerDropInvalidEmptyOversizeAndDirectoryToasts(t *testing.T) {
	ui.TakeTurn(t)
	dir := t.TempDir()
	emptyPath := filepath.Join(dir, "empty.txt")
	if err := os.WriteFile(emptyPath, nil, 0o600); err != nil {
		t.Fatalf("write empty: %v", err)
	}
	bigPath := filepath.Join(dir, "huge.bin")
	bigFile, err := os.Create(bigPath)
	if err != nil {
		t.Fatalf("create huge: %v", err)
	}
	if err := bigFile.Truncate(maxDroppedFileBytes + 1024); err != nil {
		_ = bigFile.Close()
		t.Fatalf("truncate huge: %v", err)
	}
	_ = bigFile.Close()
	onlyDir := filepath.Join(dir, "folder-only")
	if err := os.MkdirAll(onlyDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	cases := []struct {
		name     string
		paths    []string
		wantKind state.ToastKind
		wantSub  string
	}{
		{
			name:     "missing path error toast",
			paths:    []string{filepath.Join(dir, "does-not-exist.png")},
			wantKind: state.ToastError,
			wantSub:  "无法读取拖放文件",
		},
		{
			name:     "empty file error toast",
			paths:    []string{emptyPath},
			wantKind: state.ToastError,
			wantSub:  "拖放文件为空",
		},
		{
			name:     "oversize 20MB cap error toast",
			paths:    []string{bigPath},
			wantKind: state.ToastError,
			wantSub:  "20 MB",
		},
		{
			name:     "directory only warning toast",
			paths:    []string{onlyDir},
			wantKind: state.ToastWarning,
			wantSub:  "文件夹",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, _ := makeSeededStore()
			v := New(st, nil, Callbacks{})

			if got := v.HandleDroppedFiles(tc.paths); got != 0 {
				t.Fatalf("expected 0 staged files, got %d", got)
			}
			var toasts []state.Toast
			var attCount int
			st.Read(func(s *state.State) {
				toasts = append([]state.Toast(nil), s.Toasts...)
				attCount = len(s.Composer.Attachments)
			})
			if attCount != 0 {
				t.Fatalf("expected 0 staged attachments, got %d", attCount)
			}
			matched := false
			for _, ts := range toasts {
				if ts.Kind == tc.wantKind && strings.Contains(ts.Message, tc.wantSub) {
					matched = true
					break
				}
			}
			if !matched {
				t.Fatalf("expected toast (%v, containing %q), got %+v", tc.wantKind, tc.wantSub, toasts)
			}
		})
	}
}

func TestComposerDropElementDropzoneHighlightAndFocus(t *testing.T) {
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		t.Run(mode, func(t *testing.T) {
			ui.TakeTurn(t)
			st, _ := makeSeededStore()
			st.SetDark(dark)
			v := New(st, nil, Callbacks{})

			tt := ui.NewTester(func() {
				c := ui.Current()
				c.SetTheme(theme.UITheme(dark))
				v.Render()
				v.RenderOverlays()
			}, 1280, 820)
			t.Cleanup(tt.Close)
			tt.Frame()
			tt.Frame()

			dir := t.TempDir()
			pngPath := filepath.Join(dir, "drop-shot.png")
			goPath := filepath.Join(dir, "main.go")
			subDir := filepath.Join(dir, "skip-dir")
			mdPath := filepath.Join(dir, "workspace-note.md")
			_ = os.WriteFile(pngPath, makeTinyPNG(t), 0o600)
			_ = os.WriteFile(goPath, []byte("package main\n"), 0o600)
			_ = os.WriteFile(mdPath, []byte("# Dropped onto stream\n"), 0o600)
			_ = os.MkdirAll(subDir, 0o755)

			// 1. Dragging files over chat workspace stream area highlights workspace Braun dropzone.
			if !tt.DragFiles(ui.Point{X: 640, Y: 220}) {
				t.Fatalf("[%s] expected workspace stream area to accept dragged files", mode)
			}
			tt.Frame()
			if !tt.HasText("释放以添加文件到当前对话") {
				t.Fatalf("[%s] expected workspace drop overlay text while dragging over stream, texts=%v", mode, tt.Texts())
			}

			// Dragging files out clears the overlay immediately.
			tt.DragFilesOut()
			tt.Frame()
			if tt.HasText("释放以添加文件到当前对话") {
				t.Fatalf("[%s] expected workspace drop overlay cleared after DragFilesOut", mode)
			}

			// 2. Dragging files directly over composer card highlights composer dropzone.
			compRect, ok := tt.Find("草稿箱")
			if !ok {
				t.Fatalf("[%s] could not locate composer toolbar to compute drop point", mode)
			}
			dropX := compRect.X + 40
			dropY := compRect.Y - 24
			if !tt.DragFiles(ui.Point{X: dropX, Y: dropY}) {
				t.Fatalf("[%s] expected composer card to accept dragged files at (%.0f, %.0f)", mode, dropX, dropY)
			}
			tt.Frame()
			if !tt.HasText("释放以添加图片或文件附件") {
				t.Fatalf("[%s] expected composer drop overlay text while dragging over composer, texts=%v", mode, tt.Texts())
			}

			// 3. Dropping PNG + Go + directory onto composer stages 2 files, focuses composer, clears overlay, shows toast.
			if !tt.DropFiles(ui.Point{X: dropX, Y: dropY}, pngPath, goPath, subDir) {
				t.Fatalf("[%s] expected composer DropFiles to consume dropped files", mode)
			}
			tt.Frame()
			tt.Frame()
			if tt.HasText("释放以添加图片或文件附件") {
				t.Fatalf("[%s] expected composer drop overlay cleared after drop", mode)
			}
			if !tt.HasText("drop-shot.png") || !tt.HasText("main.go") {
				t.Fatalf("[%s] expected dropped attachment chips visible, texts=%v", mode, tt.Texts())
			}
			if !v.isComposerInputFocused() {
				t.Fatalf("[%s] expected composer textarea to receive focus after dropping files", mode)
			}
			if !tt.HasText("已添加 2 个拖放文件") {
				t.Fatalf("[%s] expected toast '已添加 2 个拖放文件' visible, texts=%v", mode, tt.Texts())
			}

			// 4. Dropping onto workspace stream area also stages into composer cleanly.
			if !tt.DropFiles(ui.Point{X: 640, Y: 220}, mdPath) {
				t.Fatalf("[%s] expected workspace stream DropFiles to consume dropped file", mode)
			}
			tt.Frame()
			if !tt.HasText("workspace-note.md") {
				t.Fatalf("[%s] expected workspace-note.md staged after dropping onto stream area, texts=%v", mode, tt.Texts())
			}
		})
	}
}
